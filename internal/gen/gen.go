// Package gen turns a decoded LSP metaModel into the Go source of one
// generated protocol package, such as protocol/lsp317. The output is
// deterministic and never edited by hand.
package gen

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/phillarmonic/parlando-lsp/internal/metamodel"
)

// Generate returns the formatted Go files for package pkg, keyed by file
// name. The same model always produces the same bytes.
func Generate(m *metamodel.Model, pkg, version string) (map[string][]byte, error) {
	var baseline *metamodel.Model
	if version == metamodel.V318 && m != nil && m.MetaData.Version == "3.18.0" {
		loaded, err := metamodel.Load(metamodel.V317)
		if err != nil {
			return nil, err
		}
		baseline = loaded
	}
	return generateWithBaseline(m, baseline, pkg, version)
}

// generateWithBaseline is Generate with an explicit 3.17 baseline model. It is
// used by tests that exercise the profile generator over synthetic models.
func generateWithBaseline(m, baseline *metamodel.Model, pkg, version string) (map[string][]byte, error) {
	g, err := newGenerator(m)
	if err != nil {
		return nil, err
	}
	if err = g.resolveAll(); err != nil {
		return nil, err
	}
	if baseline != nil {
		oldG, oldErr := newGenerator(baseline)
		if oldErr != nil {
			return nil, oldErr
		}
		if oldErr = oldG.resolveAll(); oldErr != nil {
			return nil, oldErr
		}
		entries, deltaErr := deriveDeltaWithGenerators(baseline, m, oldG, g)
		if deltaErr != nil {
			return nil, deltaErr
		}
		if deltaErr = validateGatingTable(entries, g.methodDefs, g); deltaErr != nil {
			return nil, deltaErr
		}
		g.baseline = oldG
		g.delta = entries
	}
	enumBody, err := g.emitEnums()
	if err != nil {
		return nil, err
	}
	testBody, err := g.emitTests(version)
	if err != nil {
		return nil, err
	}
	bodies := map[string]string{
		FileDoc:        g.emitDoc(version),
		FileStructures: g.emitStructures(),
		FileEnums:      enumBody,
		FileAliases:    g.emitAliases(),
		FileOrTypes:    g.emitOrTypes(),
		FileMethods:    g.emitMethods(),
		FileTests:      testBody,
	}
	if len(g.delta) > 0 {
		profileBody, profileErr := g.emitProfile()
		if profileErr != nil {
			return nil, profileErr
		}
		bodies[FileProfile] = profileBody
	}
	out := make(map[string][]byte, len(bodies))
	for name, body := range bodies {
		src, err := finish(pkg, version, body, name == FileDoc)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		out[name] = src
	}
	return out, nil
}

// structDef is a Go struct to emit: a named structure, a structure literal,
// or the intersection of an "and" type.
type structDef struct {
	name       string
	properties []metamodel.Property
	fields     []field
	doc        metamodel.Common
}

type field struct {
	name     string
	json     string
	typ      resolved
	doc      metamodel.Common
	optional bool
}

// orDef is a Go sum type for an or-type with two or more non-null variants or
// a named or-type alias.
type orDef struct {
	name         string
	variants     []resolved
	variantTypes []metamodel.Type
	doc          metamodel.Common
}

// aliasDef is a Go type alias for a metaModel alias that is not an or-type.
type aliasDef struct {
	name   string
	target resolved
	doc    metamodel.Common
}

// methodDef is one request or notification descriptor.
type methodDef struct {
	partialResult           *resolved
	errorData               *resolved
	registrationOptions     *resolved
	ident                   string
	method                  string
	direction               metamodel.Direction
	serverCapability        string
	clientCapability        string
	registrationMethod      string
	params                  resolved
	result                  resolved
	doc                     metamodel.Common
	notification            bool
	runtimeOwned            bool
	dynamicRegistrationOnly bool
}

type generator struct {
	m       *metamodel.Model
	names   names
	structs map[string]*metamodel.Structure
	enums   map[string]*metamodel.Enumeration
	aliases map[string]*metamodel.TypeAlias
	// aliasTypes memoizes resolved aliases; inProgress guards cycles.
	aliasTypes         map[string]resolved
	inProgress         map[string]bool
	methodVars         map[string]string
	baseline           *generator
	structDefs         []*structDef
	orDefs             []*orDef
	aliasDefs          []*aliasDef
	methodDefs         []*methodDef
	delta              []deltaEntry
	capabilityMetadata bool
}

func newGenerator(m *metamodel.Model) (*generator, error) {
	if m == nil {
		return nil, errors.New("nil metaModel")
	}
	g := &generator{
		m:                  m,
		names:              names{},
		structs:            map[string]*metamodel.Structure{},
		enums:              map[string]*metamodel.Enumeration{},
		aliases:            map[string]*metamodel.TypeAlias{},
		aliasTypes:         map[string]resolved{},
		inProgress:         map[string]bool{},
		methodVars:         map[string]string{},
		capabilityMetadata: modelHasCapabilityMetadata(m),
	}
	if err := g.names.reserve("Version"); err != nil {
		return nil, err
	}
	for i := range m.Structures {
		s := &m.Structures[i]
		if _, ok := g.structs[s.Name]; ok {
			return nil, fmt.Errorf("structure %s is declared twice", s.Name)
		}
		g.structs[s.Name] = s
		if err := g.reserveType(s.Name); err != nil {
			return nil, err
		}
	}
	for i := range m.Enumerations {
		e := &m.Enumerations[i]
		if _, ok := g.enums[e.Name]; ok {
			return nil, fmt.Errorf("enumeration %s is declared twice", e.Name)
		}
		g.enums[e.Name] = e
		if err := g.reserveType(e.Name); err != nil {
			return nil, err
		}
	}
	for i := range m.TypeAliases {
		a := &m.TypeAliases[i]
		if _, ok := g.aliases[a.Name]; ok {
			return nil, fmt.Errorf("type alias %s is declared twice", a.Name)
		}
		g.aliases[a.Name] = a
		if err := g.reserveType(a.Name); err != nil {
			return nil, err
		}
	}
	for i := range m.Enumerations {
		e := &m.Enumerations[i]
		for _, v := range e.Values {
			if err := g.names.reserve(exported(e.Name) + exported(v.Name)); err != nil {
				return nil, fmt.Errorf("enumeration %s: %w", e.Name, err)
			}
		}
	}
	if err := validateCapabilityTable(); err != nil {
		return nil, err
	}
	for i := range m.Requests {
		if err := g.reserveMethod(m.Requests[i].Method); err != nil {
			return nil, fmt.Errorf("request %s: %w", m.Requests[i].Method, err)
		}
	}
	for i := range m.Notifications {
		if err := g.reserveMethod(m.Notifications[i].Method); err != nil {
			return nil, fmt.Errorf("notification %s: %w", m.Notifications[i].Method, err)
		}
	}
	return g, nil
}

// reserveMethod reserves the descriptor variable for method. The variable uses
// the method identifier, with a Method suffix only when a generated type owns
// that identifier, as for workspace/symbol and the WorkspaceSymbol structure.
func (g *generator) reserveMethod(method string) error {
	if _, ok := g.methodVars[method]; ok {
		return fmt.Errorf("method %s is declared twice", method)
	}
	base := methodIdent(method)
	name := base
	if g.names[name] {
		name = base + "Method"
	}
	for i := 2; g.names[name]; i++ {
		name = fmt.Sprintf("%sMethod%d", base, i)
	}
	if err := g.names.reserve(name); err != nil {
		return err
	}
	g.methodVars[method] = name
	return nil
}

// reserveType takes a type name together with its helper names.
func (g *generator) reserveType(name string) error {
	goName := exported(name)
	for _, n := range []string{goName, "match" + goName, "shape" + goName, "variants" + goName} {
		if err := g.names.reserve(n); err != nil {
			return fmt.Errorf("type %s: %w", name, err)
		}
	}
	return nil
}

// claimType takes a synthesized type name and its helper names.
func (g *generator) claimType(ctx string) string {
	ctx = exported(ctx)
	if ctx == "" {
		ctx = "Anonymous"
	}
	for i := 1; ; i++ {
		name := ctx
		if i > 1 {
			name = fmt.Sprintf("%s%d", ctx, i)
		}
		if !g.names[name] && !g.names["match"+name] && !g.names["shape"+name] && !g.names["variants"+name] {
			g.names[name], g.names["match"+name], g.names["shape"+name], g.names["variants"+name] = true, true, true, true
			return name
		}
	}
}

// resolveAll walks the model in metaModel order so synthesized names are
// stable.
func (g *generator) resolveAll() error {
	for i := range g.m.Structures {
		s := &g.m.Structures[i]
		props, err := g.flatten(s, map[string]bool{})
		if err != nil {
			return err
		}
		if _, err := g.addStruct(exported(s.Name), s.Common, props); err != nil {
			return fmt.Errorf("structure %s: %w", s.Name, err)
		}
	}
	for i := range g.m.TypeAliases {
		if _, err := g.resolveAlias(g.m.TypeAliases[i].Name); err != nil {
			return err
		}
	}
	for i := range g.m.Requests {
		if err := g.addRequest(&g.m.Requests[i]); err != nil {
			return fmt.Errorf("request %s: %w", g.m.Requests[i].Method, err)
		}
	}
	for i := range g.m.Notifications {
		if err := g.addNotification(&g.m.Notifications[i]); err != nil {
			return fmt.Errorf("notification %s: %w", g.m.Notifications[i].Method, err)
		}
	}
	return nil
}

// addRequest resolves every type expression a request names and records its
// descriptor. Resolving here also generates or-types and structure literals
// reachable only from method params or results.
func (g *generator) addRequest(r *metamodel.Request) error {
	ident := methodIdent(r.Method)
	params, err := g.resolveParams(r.Params, ident)
	if err != nil {
		return err
	}
	if r.Result == nil {
		return errors.New("no result type")
	}
	result, err := g.resolve(r.Result, ident+"Result")
	if err != nil {
		return err
	}
	capability, err := g.resolveServerCapability(r.Method, r.ServerCapability, r.MessageDirection)
	if err != nil {
		return err
	}
	d := &methodDef{
		ident:                   g.methodVars[r.Method],
		method:                  r.Method,
		direction:               r.MessageDirection,
		serverCapability:        capability.serverCapability,
		clientCapability:        r.ClientCapability,
		registrationMethod:      r.RegistrationMethod,
		params:                  params,
		result:                  result,
		doc:                     r.Common,
		runtimeOwned:            capability.runtimeOwned,
		dynamicRegistrationOnly: capability.dynamicRegistrationOnly,
	}
	if r.PartialResult != nil {
		v, resolveErr := g.resolve(r.PartialResult, ident+"PartialResult")
		if resolveErr != nil {
			return resolveErr
		}
		d.partialResult = &v
	}
	if r.ErrorData != nil {
		v, resolveErr := g.resolve(r.ErrorData, ident+"ErrorData")
		if resolveErr != nil {
			return resolveErr
		}
		d.errorData = &v
	}
	if r.RegistrationOptions != nil {
		v, resolveErr := g.resolve(r.RegistrationOptions, ident+"RegistrationOptions")
		if resolveErr != nil {
			return resolveErr
		}
		d.registrationOptions = &v
	}
	g.methodDefs = append(g.methodDefs, d)
	return nil
}

func (g *generator) addNotification(n *metamodel.Notification) error {
	ident := methodIdent(n.Method)
	params, err := g.resolveParams(n.Params, ident)
	if err != nil {
		return err
	}
	capability, err := g.resolveServerCapability(n.Method, n.ServerCapability, n.MessageDirection)
	if err != nil {
		return err
	}
	d := &methodDef{
		ident:                   g.methodVars[n.Method],
		method:                  n.Method,
		notification:            true,
		direction:               n.MessageDirection,
		serverCapability:        capability.serverCapability,
		clientCapability:        n.ClientCapability,
		registrationMethod:      n.RegistrationMethod,
		params:                  params,
		doc:                     n.Common,
		runtimeOwned:            capability.runtimeOwned,
		dynamicRegistrationOnly: capability.dynamicRegistrationOnly,
	}
	if n.RegistrationOptions != nil {
		v, resolveErr := g.resolve(n.RegistrationOptions, ident+"RegistrationOptions")
		if resolveErr != nil {
			return resolveErr
		}
		d.registrationOptions = &v
	}
	g.methodDefs = append(g.methodDefs, d)
	return nil
}

func (g *generator) resolveParams(t *metamodel.Type, ident string) (resolved, error) {
	if t == nil {
		return resolved{expr: "protocol.NoParams", canon: "protocol.NoParams", match: "protocol.MatchAny"}, nil
	}
	return g.resolve(t, ident+"Params")
}

// flatten returns the properties of s with those it extends and mixes in,
// parents first. A property redeclared lower down replaces the inherited one
// in place.
func (g *generator) flatten(s *metamodel.Structure, seen map[string]bool) ([]metamodel.Property, error) {
	if seen[s.Name] {
		return nil, fmt.Errorf("structure %s inherits from itself", s.Name)
	}
	seen[s.Name] = true
	defer delete(seen, s.Name)
	var props []metamodel.Property
	parents := append(append([]metamodel.Type{}, s.Extends...), s.Mixins...)
	for _, parent := range parents {
		p, ok := g.structs[parent.Name]
		if parent.Kind != metamodel.KindReference || !ok {
			return nil, fmt.Errorf("%s: cannot inherit from %s %q", s.Name, parent.Kind, parent.Name)
		}
		inherited, err := g.flatten(p, seen)
		if err != nil {
			return nil, err
		}
		props = mergeProperties(props, inherited)
	}
	return mergeProperties(props, s.Properties), nil
}

func mergeProperties(into, add []metamodel.Property) []metamodel.Property {
	for _, p := range add {
		replaced := false
		for i := range into {
			if into[i].Name == p.Name {
				into[i] = p
				replaced = true
				break
			}
		}
		if !replaced {
			into = append(into, p)
		}
	}
	return into
}

// addStruct records a struct and resolves its fields.
func (g *generator) addStruct(name string, doc metamodel.Common, props []metamodel.Property) (*structDef, error) {
	d := &structDef{name: name, doc: doc, properties: props}
	g.structDefs = append(g.structDefs, d)
	taken := map[string]bool{}
	for i := range props {
		p := &props[i]
		r, err := g.resolve(&p.Type, name+exported(p.Name))
		if err != nil {
			return nil, fmt.Errorf("property %s: %w", p.Name, err)
		}
		fn := fieldName(p.Name)
		if taken[fn] {
			return nil, fmt.Errorf("two properties map to field %s", fn)
		}
		taken[fn] = true
		d.fields = append(d.fields, field{name: fn, json: p.Name, optional: p.Optional, typ: r, doc: p.Common})
	}
	return d, nil
}

func (g *generator) emitDoc(version string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "// Version is the LSP specification version of this package.\n")
	fmt.Fprintf(&b, "const Version = %s\n", strconv.Quote(version))
	return b.String()
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}
