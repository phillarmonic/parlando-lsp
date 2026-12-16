package gen

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"

	"github.com/phillarmonic/parlando-lsp/internal/metamodel"
)

// deltaKind classifies one structural addition in the newer metaModel.
type deltaKind string

const (
	deltaPropertyAdded deltaKind = "property-added"
	deltaUnionArmAdded deltaKind = "union-arm-added"
	deltaMethodAdded   deltaKind = "method-added"
)

// deltaEntry is one 3.18-only wire addition discovered by structurally diffing
// the two metaModels. Entries are keyed by Key for the reviewed gating table.
type deltaEntry struct {
	Key              string
	Kind             deltaKind
	Structure        string // new lsp318 Go struct owning a property or field
	Alias            string // new lsp318 or-type alias owning a widened union
	OldType          string // matching lsp317 Go type for the oracle tests
	JSONName         string // LSP field name (or method field such as partialResult)
	Arm              string // Go arm name added to a union, or "null"
	Method           string // method name for deltaMethodAdded
	ClientCapability string // metaModel clientCapability for method rows
	Direction        metamodel.Direction
}

type deltaBuilder struct {
	oldM, newM *metamodel.Model
	oldG, newG *generator
	entries    map[string]deltaEntry
}

type deltaContext struct {
	ownerKind string // "struct" or "alias"
	owner     string // Go name of the lsp318 struct or alias
	oldTarget string // matching lsp317 Go type name
	field     string // JSON field name when inside a field
	method    string // method name for method type deltas
}

// deriveDelta computes the structural 3.17 -> 3.18 difference table. It never
// reads since annotations. Pure literal-to-structure extractions with the same
// wire shape produce no entries; only real additions and widenings do.
func deriveDelta(oldM, newM *metamodel.Model) ([]deltaEntry, error) {
	oldG, err := newGenerator(oldM)
	if err != nil {
		return nil, err
	}
	if err = oldG.resolveAll(); err != nil {
		return nil, err
	}
	newG, err := newGenerator(newM)
	if err != nil {
		return nil, err
	}
	if err = newG.resolveAll(); err != nil {
		return nil, err
	}
	return deriveDeltaWithGenerators(oldM, newM, oldG, newG)
}

func deriveDeltaWithGenerators(oldM, newM *metamodel.Model, oldG, newG *generator) ([]deltaEntry, error) {
	b := &deltaBuilder{oldM: oldM, newM: newM, oldG: oldG, newG: newG, entries: map[string]deltaEntry{}}
	oldStructs := map[string]bool{}
	for i := range oldM.Structures {
		oldStructs[oldM.Structures[i].Name] = true
	}
	oldAliases := map[string]bool{}
	for i := range oldM.TypeAliases {
		oldAliases[oldM.TypeAliases[i].Name] = true
	}

	// Common structures: compare flattened property sets.
	for i := range newM.Structures {
		s := &newM.Structures[i]
		if !oldStructs[s.Name] {
			continue
		}
		ctx := deltaContext{ownerKind: "struct", owner: exported(s.Name), oldTarget: exported(s.Name)}
		if err := b.diffStruct(ctx, oldG.structs[s.Name], s); err != nil {
			return nil, fmt.Errorf("structure %s: %w", s.Name, err)
		}
	}

	// Common aliases: compare their type expressions.
	for i := range newM.TypeAliases {
		a := &newM.TypeAliases[i]
		if !oldAliases[a.Name] {
			continue
		}
		oldAlias := oldG.aliases[a.Name]
		ctx := deltaContext{ownerKind: "alias", owner: exported(a.Name), oldTarget: exported(a.Name)}
		if err := b.diffType(ctx, &oldAlias.Type, &a.Type); err != nil {
			return nil, fmt.Errorf("alias %s: %w", a.Name, err)
		}
	}

	// Methods: new methods and changed params/results/partial results.
	oldRequests := map[string]*metamodel.Request{}
	for i := range oldM.Requests {
		oldRequests[oldM.Requests[i].Method] = &oldM.Requests[i]
	}
	for i := range newM.Requests {
		r := &newM.Requests[i]
		old, ok := oldRequests[r.Method]
		if !ok {
			b.addMethodDelta(r.Method, r.MessageDirection, r.ClientCapability)
			continue
		}
		if err := b.diffMethodType(r.Method, "params", old.Params, r.Params); err != nil {
			return nil, err
		}
		if err := b.diffMethodType(r.Method, "result", old.Result, r.Result); err != nil {
			return nil, err
		}
		if err := b.diffMethodType(r.Method, "partialResult", old.PartialResult, r.PartialResult); err != nil {
			return nil, err
		}
		if err := b.diffMethodType(r.Method, "errorData", old.ErrorData, r.ErrorData); err != nil {
			return nil, err
		}
		if err := b.diffMethodType(r.Method, "registrationOptions", old.RegistrationOptions, r.RegistrationOptions); err != nil {
			return nil, err
		}
		delete(oldRequests, r.Method)
	}
	if len(oldRequests) > 0 {
		removed := slices.Sorted(maps.Keys(oldRequests))
		return nil, fmt.Errorf("newer metaModel removes request(s): %s", strings.Join(removed, ", "))
	}
	oldNotifications := map[string]*metamodel.Notification{}
	for i := range oldM.Notifications {
		oldNotifications[oldM.Notifications[i].Method] = &oldM.Notifications[i]
	}
	for i := range newM.Notifications {
		n := &newM.Notifications[i]
		old, ok := oldNotifications[n.Method]
		if !ok {
			b.addMethodDelta(n.Method, n.MessageDirection, n.ClientCapability)
			continue
		}
		if err := b.diffMethodType(n.Method, "params", old.Params, n.Params); err != nil {
			return nil, err
		}
		if err := b.diffMethodType(n.Method, "registrationOptions", old.RegistrationOptions, n.RegistrationOptions); err != nil {
			return nil, err
		}
		delete(oldNotifications, n.Method)
	}
	if len(oldNotifications) > 0 {
		removed := slices.Sorted(maps.Keys(oldNotifications))
		return nil, fmt.Errorf("newer metaModel removes notification(s): %s", strings.Join(removed, ", "))
	}

	out := make([]deltaEntry, 0, len(b.entries))
	for _, e := range b.entries {
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out, nil
}

func (b *deltaBuilder) addMethodDelta(method string, direction metamodel.Direction, clientCapability string) {
	key := "method:" + method
	b.entries[key] = deltaEntry{
		Key:              key,
		Kind:             deltaMethodAdded,
		Method:           method,
		Direction:        direction,
		ClientCapability: clientCapability,
	}
}

func (b *deltaBuilder) addPropertyAdded(ctx deltaContext, structure, jsonName string) {
	key := "property:" + structure + "." + jsonName
	oldType := ctx.oldTarget
	if oldType == "" {
		oldType = structure
	}
	b.entries[key] = deltaEntry{
		Key:       key,
		Kind:      deltaPropertyAdded,
		Structure: structure,
		OldType:   oldType,
		JSONName:  jsonName,
	}
}

func (b *deltaBuilder) addUnionArm(ctx deltaContext, alias bool, arm string) {
	oldType := ctx.oldTarget
	if oldType == "" {
		oldType = ctx.owner
	}
	if alias {
		key := "union-arm:" + ctx.owner + "." + arm
		b.entries[key] = deltaEntry{
			Key:      key,
			Kind:     deltaUnionArmAdded,
			Alias:    ctx.owner,
			OldType:  oldType,
			JSONName: ctx.field,
			Arm:      arm,
			Method:   ctx.method,
		}
		return
	}
	key := "union-arm:" + ctx.owner + "." + ctx.field + "." + arm
	b.entries[key] = deltaEntry{
		Key:       key,
		Kind:      deltaUnionArmAdded,
		Structure: ctx.owner,
		OldType:   oldType,
		JSONName:  ctx.field,
		Arm:       arm,
	}
}

func (b *deltaBuilder) diffMethodType(method, field string, oldT, newT *metamodel.Type) error {
	if field == "registrationOptions" || field == "errorData" {
		return nil
	}
	if oldT == nil && newT == nil {
		return nil
	}
	if oldT == nil || newT == nil {
		if field == "registrationOptions" || field == "errorData" {
			return nil
		}
		return fmt.Errorf("method %s %s changed presence, which the delta table cannot express", method, field)
	}
	// Expand a new alias referenced by a method signature so the old type can
	// be compared against its union arms.
	ownerKind, owner := "alias", ""
	if newT.Kind == metamodel.KindReference {
		if _, ok := b.oldG.aliases[newT.Name]; !ok {
			if _, ok := b.newG.aliases[newT.Name]; ok {
				owner = exported(newT.Name)
				ownerKind = "alias"
			}
		}
	}
	if owner == "" {
		ownerKind = "method"
		owner = method
	}
	oldTarget := methodTypeName(oldT)
	if ownerKind == "alias" && oldTarget == "" {
		oldTarget = owner
	}
	ctx := deltaContext{ownerKind: ownerKind, owner: owner, oldTarget: oldTarget, field: field, method: method}
	// A new alias expands to its type expression for comparison.
	expandedNew := newT
	if newT.Kind == metamodel.KindReference {
		if a, ok := b.newG.aliases[newT.Name]; ok {
			if _, old := b.oldG.aliases[newT.Name]; !old {
				expandedNew = &a.Type
			}
		}
	}
	if err := b.diffType(ctx, oldT, expandedNew); err != nil {
		return fmt.Errorf("method %s %s: %w", method, field, err)
	}
	return nil
}

func (b *deltaBuilder) diffStruct(ctx deltaContext, oldS, newS *metamodel.Structure) error {
	oldProps, err := b.oldG.flatten(oldS, map[string]bool{})
	if err != nil {
		return err
	}
	newProps, err := b.newG.flatten(newS, map[string]bool{})
	if err != nil {
		return err
	}
	return b.diffProps(ctx, oldProps, newProps)
}

func (b *deltaBuilder) diffProps(ctx deltaContext, oldProps, newProps []metamodel.Property) error {
	oldMap := make(map[string]*metamodel.Property, len(oldProps))
	for i := range oldProps {
		oldMap[oldProps[i].Name] = &oldProps[i]
	}
	newMap := make(map[string]bool, len(newProps))
	for i := range newProps {
		newMap[newProps[i].Name] = true
	}
	for i := range oldProps {
		old := &oldProps[i]
		if !newMap[old.Name] {
			return fmt.Errorf("property %s.%s was removed", ctx.owner, old.Name)
		}
	}
	for i := range newProps {
		p := &newProps[i]
		old, ok := oldMap[p.Name]
		if !ok {
			if !p.Optional {
				return fmt.Errorf("new required property %s.%s cannot be expressed", ctx.owner, p.Name)
			}
			if ctx.ownerKind == "struct" {
				b.addPropertyAdded(ctx, ctx.owner, p.Name)
			}
			continue
		}
		if old.Optional != p.Optional {
			return fmt.Errorf("property %s.%s changed optionality from %v to %v", ctx.owner, p.Name, old.Optional, p.Optional)
		}
		propCtx := ctx
		propCtx.field = p.Name
		if err := b.diffType(propCtx, &old.Type, &p.Type); err != nil {
			return fmt.Errorf("%s.%s: %w", ctx.owner, p.Name, err)
		}
	}
	return nil
}

// objectShape reports whether t is an object shape and returns its flattened
// properties and the exported Go name when t is a named structure in g.
func (b *deltaBuilder) objectShape(g *generator, t *metamodel.Type, seen map[string]bool) ([]metamodel.Property, string, bool) {
	if t == nil {
		return nil, "", false
	}
	switch t.Kind {
	case metamodel.KindLiteral:
		return t.Literal.Properties, "", true
	case metamodel.KindReference:
		if seen[t.Name] {
			return nil, "", false
		}
		next := make(map[string]bool, len(seen)+1)
		maps.Copy(next, seen)
		next[t.Name] = true
		if s, ok := g.structs[t.Name]; ok {
			props, err := g.flatten(s, map[string]bool{})
			if err != nil {
				return nil, "", false
			}
			return props, exported(t.Name), true
		}
		if a, ok := g.aliases[t.Name]; ok {
			return b.objectShape(g, &a.Type, next)
		}
	case metamodel.KindAnd:
		var props []metamodel.Property
		for i := range t.Items {
			p, _, ok := b.objectShape(g, &t.Items[i], seen)
			if !ok {
				return nil, "", false
			}
			props = mergeProperties(props, p)
		}
		return props, "", true
	}
	return nil, "", false
}

// resolveNonUnion resolves aliases and enumerations to a base/object/union shape.
func resolveNonUnion(g *generator, t *metamodel.Type, seen map[string]bool) *metamodel.Type {
	if t == nil || t.Kind != metamodel.KindReference {
		return t
	}
	if seen[t.Name] {
		return t
	}
	next := make(map[string]bool, len(seen)+1)
	maps.Copy(next, seen)
	next[t.Name] = true
	if _, ok := g.structs[t.Name]; ok {
		return t
	}
	if e, ok := g.enums[t.Name]; ok {
		return resolveNonUnion(g, &e.Type, next)
	}
	if a, ok := g.aliases[t.Name]; ok {
		return resolveNonUnion(g, &a.Type, next)
	}
	return t
}

func baseClass(name string) string {
	switch name {
	case metamodel.BaseURI, metamodel.BaseDocumentURI, metamodel.BaseString, metamodel.BaseRegExp:
		return "string"
	case metamodel.BaseInteger, metamodel.BaseUinteger, metamodel.BaseDecimal:
		return "number"
	case metamodel.BaseBoolean:
		return "boolean"
	case metamodel.BaseNull:
		return "null"
	}
	return name
}

func requiredSignature(props []metamodel.Property) string {
	var required, literals []string
	for i := range props {
		p := &props[i]
		if !p.Optional {
			required = append(required, p.Name)
		}
		if p.Type.Kind == metamodel.KindStringLiteral {
			if s, ok := p.Type.Value.(string); ok {
				literals = append(literals, p.Name+"="+s)
			}
		}
	}
	slices.Sort(required)
	slices.Sort(literals)
	return strings.Join(required, ",") + "|" + strings.Join(literals, ",")
}

func sameReferenceName(oldT, newT *metamodel.Type) (string, bool) {
	if oldT.Kind == metamodel.KindReference && newT.Kind == metamodel.KindReference && oldT.Name == newT.Name {
		return oldT.Name, true
	}
	return "", false
}

// armsOf returns the union arms of t, expanding a top-level alias to its or-type.
func (b *deltaBuilder) armsOf(g *generator, t *metamodel.Type, seen map[string]bool) ([]metamodel.Type, bool) {
	if t == nil {
		return nil, false
	}
	if t.Kind == metamodel.KindOr {
		return t.Items, true
	}
	if t.Kind == metamodel.KindReference {
		if seen[t.Name] {
			return []metamodel.Type{*t}, false
		}
		if a, ok := g.aliases[t.Name]; ok {
			next := make(map[string]bool, len(seen)+1)
			maps.Copy(next, seen)
			next[t.Name] = true
			if a.Type.Kind == metamodel.KindOr {
				return a.Type.Items, true
			}
			return b.armsOf(g, &a.Type, next)
		}
	}
	return []metamodel.Type{*t}, false
}

// armMatchKey identifies corresponding union arms across models without
// being confused by literal-to-structure extractions.
func (b *deltaBuilder) armMatchKey(g *generator, t *metamodel.Type) string {
	r := resolveNonUnion(g, t, map[string]bool{})
	if r == nil {
		return "nil"
	}
	switch r.Kind {
	case metamodel.KindBase:
		return "base:" + baseClass(r.Name)
	case metamodel.KindReference:
		if _, ok := g.structs[r.Name]; ok {
			if props, _, ok := b.objectShape(g, r, map[string]bool{}); ok {
				return "object:" + requiredSignature(props)
			}
		}
		return "ref:" + r.Name
	case metamodel.KindLiteral, metamodel.KindAnd:
		if props, _, ok := b.objectShape(g, r, map[string]bool{}); ok {
			return "object:" + requiredSignature(props)
		}
	case metamodel.KindArray:
		return "array:" + b.armMatchKey(g, r.Element)
	case metamodel.KindMap:
		return "map:" + b.armMatchKey(g, r.MapValue)
	case metamodel.KindOr:
		keys := make([]string, len(r.Items))
		for i := range r.Items {
			keys[i] = b.armMatchKey(g, &r.Items[i])
		}
		slices.Sort(keys)
		return "or:" + strings.Join(keys, "|")
	}
	return string(r.Kind)
}

func (b *deltaBuilder) diffType(ctx deltaContext, oldT, newT *metamodel.Type) error {
	if oldT == nil || newT == nil {
		if oldT != newT {
			return errors.New("type changed presence")
		}
		return nil
	}
	// Same named reference: its declaration is diffed at its own top level.
	if _, ok := sameReferenceName(oldT, newT); ok {
		return nil
	}
	// Unwrap non-union aliases/enums for wire-kind comparisons.
	oldR := resolveNonUnion(b.oldG, oldT, map[string]bool{})
	newR := resolveNonUnion(b.newG, newT, map[string]bool{})
	if oldR != nil && newR != nil && oldR.Kind == metamodel.KindBase && newR.Kind == metamodel.KindBase &&
		baseClass(oldR.Name) == baseClass(newR.Name) {
		return nil
	}
	// Arrays/maps recurse on element/value types.
	if oldT.Kind == metamodel.KindArray && newT.Kind == metamodel.KindArray {
		return b.diffType(ctx, oldT.Element, newT.Element)
	}
	if oldT.Kind == metamodel.KindMap && newT.Kind == metamodel.KindMap {
		if b.armMatchKey(b.oldG, oldT.Key) != b.armMatchKey(b.newG, newT.Key) {
			return errors.New("map key type changed")
		}
		return b.diffType(ctx, oldT.MapValue, newT.MapValue)
	}
	// Object-to-object comparison: literal-to-structure extraction or shape change.
	oldProps, oldName, oldOK := b.objectShape(b.oldG, oldT, map[string]bool{})
	newProps, newName, newOK := b.objectShape(b.newG, newT, map[string]bool{})
	if oldOK && newOK {
		owner := ctx.owner
		if newName != "" {
			owner = newName
		}
		if oldName != "" && oldName == owner && newName == oldName {
			// same structure already compared at its own top level
			return nil
		}
		next := ctx
		if newName != "" {
			next = deltaContext{ownerKind: "struct", owner: newName, oldTarget: b.oldTargetFor(ctx, oldProps, newName), field: ctx.field, method: ctx.method}
		}
		return b.diffProps(next, oldProps, newProps)
	}
	// Union handling: expand aliases when one side is an or-type.
	oldArms, oldIsOr := b.armsOf(b.oldG, oldT, map[string]bool{})
	newArms, newIsOr := b.armsOf(b.newG, newT, map[string]bool{})
	if oldIsOr || newIsOr {
		usedNew := make([]bool, len(newArms))
		matchedOld := 0
		for i := range oldArms {
			oa := &oldArms[i]
			match := -1
			for j := range newArms {
				if usedNew[j] {
					continue
				}
				if _, ok := sameReferenceName(oa, &newArms[j]); ok {
					match = j
					break
				}
			}
			if match < 0 {
				oldKey := b.armMatchKey(b.oldG, oa)
				for j := range newArms {
					if usedNew[j] {
						continue
					}
					if oldKey == b.armMatchKey(b.newG, &newArms[j]) {
						match = j
						break
					}
				}
			}
			if match < 0 {
				return fmt.Errorf("union arm %s at %s.%s was removed or narrowed", b.armName(b.oldG, oa), ctx.owner, ctx.field)
			}
			usedNew[match] = true
			matchedOld++
			// For matched arms, compare nested shape when both are object-like
			// and correspondence is not the same named reference.
			if _, same := sameReferenceName(oa, &newArms[match]); same {
				continue
			}
			oaProps, _, oaOK := b.objectShape(b.oldG, oa, map[string]bool{})
			naProps, naName, naOK := b.objectShape(b.newG, &newArms[match], map[string]bool{})
			if oaOK && naOK {
				next := ctx
				if naName != "" {
					next = deltaContext{ownerKind: "struct", owner: naName, oldTarget: b.oldTargetFor(ctx, oaProps, naName), field: ctx.field, method: ctx.method}
				}
				if err := b.diffProps(next, oaProps, naProps); err != nil {
					return err
				}
				continue
			}
			if _, ok := sameReferenceName(oa, &newArms[match]); !ok {
				// Recurse for arrays/maps inside union arms.
				if err := b.diffType(ctx, oa, &newArms[match]); err != nil {
					return err
				}
			}
		}
		_ = matchedOld
		for j := range newArms {
			if usedNew[j] {
				continue
			}
			arm := b.armName(b.newG, &newArms[j])
			b.addUnionArm(ctx, ctx.ownerKind == "alias", arm)
		}
		return nil
	}
	if oldOK != newOK {
		return fmt.Errorf("wire shape changed between object and non-object at %s", ctx.owner)
	}
	// References to the same wire base through aliases are equal.
	oldKey := b.armMatchKey(b.oldG, oldT)
	newKey := b.armMatchKey(b.newG, newT)
	if oldKey == newKey {
		return nil
	}
	return fmt.Errorf("type changed at %s.%s from %s to %s in a way the delta table cannot express", ctx.owner, ctx.field, oldKey, newKey)
}

func methodTypeName(t *metamodel.Type) string {
	if t != nil && t.Kind == metamodel.KindReference {
		return exported(t.Name)
	}
	return ""
}

// oldTargetFor maps a new lsp318 structure onto the matching lsp317 type
// generated for the 3.17 shape it replaced.
func (b *deltaBuilder) oldTargetFor(ctx deltaContext, oldProps []metamodel.Property, newName string) string {
	for _, d := range b.oldG.structDefs {
		if d.name == newName {
			return newName
		}
	}
	if ctx.ownerKind == "struct" {
		for _, d := range b.oldG.structDefs {
			if d.name != ctx.owner {
				continue
			}
			for _, f := range d.fields {
				if f.json == ctx.field {
					return strings.TrimPrefix(f.typ.expr, "*")
				}
			}
		}
	}
	if ctx.ownerKind == "alias" {
		sig := "object:" + requiredSignature(oldProps)
		for _, d := range b.oldG.orDefs {
			if d.name != ctx.owner {
				continue
			}
			for i := range d.variantTypes {
				if b.armMatchKey(b.oldG, &d.variantTypes[i]) == sig {
					return d.variants[i].expr
				}
			}
		}
		return ctx.owner
	}
	if ctx.oldTarget != "" {
		return ctx.oldTarget
	}
	if newName != "" {
		return newName
	}
	return ctx.owner
}

func (b *deltaBuilder) armName(g *generator, t *metamodel.Type) string {
	if t.Kind == metamodel.KindReference {
		return exported(t.Name)
	}
	if t.Kind == metamodel.KindBase && t.Name == metamodel.BaseNull {
		return "null"
	}
	r := resolveNonUnion(g, t, map[string]bool{})
	if r == nil {
		return "nil"
	}
	if r.Kind == metamodel.KindReference {
		return exported(r.Name)
	}
	if r.Kind == metamodel.KindBase {
		return r.Name
	}
	return string(r.Kind)
}
