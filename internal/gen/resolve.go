package gen

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/phillarmonic/parlando-lsp/internal/metamodel"
)

// resolved is a metaModel type expression mapped to Go.
type resolved struct {
	// nullableInner is the wrapped type of a protocol.Nullable field.
	nullableInner *resolved
	// expr is the Go type expression.
	expr string
	// canon is expr with aliases expanded, so two variants that are the same
	// Go type can be detected.
	canon string
	// match is a protocol.Matcher expression for the type.
	match string
	// pointer is true when an optional field holds *expr so absent and zero
	// stay distinct. Slices, maps, sum types, Nullable, and raw LSPAny have
	// their own zero that means absent.
	pointer bool
	// nullSafe marks types that accept an explicit JSON null without being a
	// wrong kind: nullable wrappers, arrays, maps, and raw LSPAny.
	nullSafe bool
}

// lspAny and its companions are generated as aliases to the protocol raw JSON
// wrappers so arbitrary JSON keeps member order and number lexemes.
const (
	lspAny    = "LSPAny"
	lspObject = "LSPObject"
	lspArray  = "LSPArray"
)

var baseTypes = map[string]resolved{
	metamodel.BaseURI: {expr: "string", canon: "string", match: "protocol.MatchString", pointer: true},
	metamodel.BaseDocumentURI: {
		expr: "string", canon: "string", match: "protocol.MatchString", pointer: true,
	},
	metamodel.BaseInteger: {expr: "int32", canon: "int32", match: "protocol.MatchInteger", pointer: true},
	metamodel.BaseUinteger: {
		expr: "uint32", canon: "uint32", match: "protocol.MatchUinteger", pointer: true,
	},
	metamodel.BaseDecimal: {expr: "float64", canon: "float64", match: "protocol.MatchDecimal", pointer: true},
	metamodel.BaseRegExp:  {expr: "string", canon: "string", match: "protocol.MatchString", pointer: true},
	metamodel.BaseString:  {expr: "string", canon: "string", match: "protocol.MatchString", pointer: true},
	metamodel.BaseBoolean: {expr: "bool", canon: "bool", match: "protocol.MatchBool", pointer: true},
	metamodel.BaseNull: {
		expr: "protocol.Null", canon: "protocol.Null", match: "protocol.MatchNull", nullSafe: true,
	},
}

// resolve maps t to Go. ctx names any type that has to be synthesized for it,
// such as a structure literal or an anonymous or-type.
func (g *generator) resolve(t *metamodel.Type, ctx string) (resolved, error) {
	switch t.Kind {
	case metamodel.KindBase:
		r, ok := baseTypes[t.Name]
		if !ok {
			return resolved{}, fmt.Errorf("unknown base type %q", t.Name)
		}
		r.canon = r.expr
		return r, nil
	case metamodel.KindReference:
		return g.resolveReference(t.Name)
	case metamodel.KindArray:
		e, err := g.resolve(t.Element, ctx)
		if err != nil {
			return resolved{}, err
		}
		return resolved{
			expr:     "[]" + e.expr,
			canon:    "[]" + e.canon,
			match:    fmt.Sprintf("func(v jsontext.Value) int { return protocol.MatchArray(v, %s) }", e.match),
			nullSafe: true,
		}, nil
	case metamodel.KindMap:
		k, err := g.resolve(t.Key, ctx+"Key")
		if err != nil {
			return resolved{}, err
		}
		v, err := g.resolve(t.MapValue, ctx+"Value")
		if err != nil {
			return resolved{}, err
		}
		return resolved{
			expr:     fmt.Sprintf("map[%s]%s", k.expr, v.expr),
			canon:    fmt.Sprintf("map[%s]%s", k.canon, v.canon),
			match:    fmt.Sprintf("func(v jsontext.Value) int { return protocol.MatchMap(v, %s) }", v.match),
			nullSafe: true,
		}, nil
	case metamodel.KindTuple:
		return g.resolveTuple(t, ctx)
	case metamodel.KindStringLiteral:
		s, _ := t.Value.(string)
		return resolved{
			expr: "string", canon: "string", pointer: true,
			match: fmt.Sprintf("func(v jsontext.Value) int { return protocol.MatchStringLiteral(v, %s) }", strconv.Quote(s)),
		}, nil
	case metamodel.KindLiteral:
		name := g.claimType(ctx)
		if _, err := g.addStruct(name, t.Literal.Common, t.Literal.Properties); err != nil {
			return resolved{}, err
		}
		return named(name, true), nil
	case metamodel.KindAnd:
		return g.resolveAnd(t, ctx)
	case metamodel.KindOr:
		return g.resolveOr(t, ctx, "", metamodel.Common{})
	default:
		return resolved{}, fmt.Errorf("unsupported type kind %q", t.Kind)
	}
}

// named is a reference to a generated named type.
func named(name string, pointer bool) resolved {
	return resolved{expr: name, canon: name, match: "match" + name, pointer: pointer}
}

func (g *generator) resolveReference(name string) (resolved, error) {
	if _, ok := g.structs[name]; ok {
		return named(exported(name), true), nil
	}
	if _, ok := g.enums[name]; ok {
		return named(exported(name), true), nil
	}
	if _, ok := g.aliases[name]; ok {
		return g.resolveAlias(name)
	}
	return resolved{}, fmt.Errorf("unknown reference %q", name)
}

// resolveAlias maps a type alias. An or-type alias becomes a named sum type;
// any other alias becomes a Go alias of its target.
func (g *generator) resolveAlias(name string) (resolved, error) {
	if r, ok := g.aliasTypes[name]; ok {
		return r, nil
	}
	a, ok := g.aliases[name]
	if !ok {
		return resolved{}, fmt.Errorf("unknown type alias %q", name)
	}
	goName := exported(name)
	switch name {
	case lspAny:
		r := resolved{
			expr: goName, canon: "protocol.RawValue", match: "match" + goName, nullSafe: true,
		}
		g.aliasDefs = append(g.aliasDefs, &aliasDef{
			name: goName, doc: a.Common,
			target: resolved{expr: "protocol.RawValue", match: "protocol.MatchAny"},
		})
		g.aliasTypes[name] = r
		return r, nil
	case lspObject:
		r := resolved{
			expr: goName, canon: "protocol.RawObject", match: "match" + goName, pointer: true,
		}
		g.aliasDefs = append(g.aliasDefs, &aliasDef{
			name: goName, doc: a.Common,
			target: resolved{
				expr:  "protocol.RawObject",
				match: "func(v jsontext.Value) int { return protocol.MatchMap(v, protocol.MatchAny) }",
			},
		})
		g.aliasTypes[name] = r
		return r, nil
	case lspArray:
		r := resolved{
			expr: goName, canon: "protocol.RawArray", match: "match" + goName, nullSafe: true,
		}
		g.aliasDefs = append(g.aliasDefs, &aliasDef{
			name: goName, doc: a.Common,
			target: resolved{
				expr:  "protocol.RawArray",
				match: "func(v jsontext.Value) int { return protocol.MatchArray(v, protocol.MatchAny) }",
			},
		})
		g.aliasTypes[name] = r
		return r, nil
	}
	if g.inProgress[name] {
		return resolved{}, fmt.Errorf("type alias %s refers to itself", name)
	}
	g.inProgress[name] = true
	defer delete(g.inProgress, name)

	if a.Type.Kind == metamodel.KindOr {
		hasNull := false
		for _, item := range a.Type.Items {
			if item.IsNull() {
				hasNull = true
				break
			}
		}
		if !hasNull {
			// Register the nominal sum type before resolving its arms so a
			// recursive structure can refer back to it.
			placeholder := named(goName, false)
			g.aliasTypes[name] = placeholder
		}
		r, err := g.resolveOr(&a.Type, goName, goName, a.Common)
		if err != nil {
			delete(g.aliasTypes, name)
			return resolved{}, fmt.Errorf("type alias %s: %w", name, err)
		}
		g.aliasTypes[name] = r
		return r, nil
	}
	target, err := g.resolve(&a.Type, goName)
	if err != nil {
		return resolved{}, fmt.Errorf("type alias %s: %w", name, err)
	}
	r := resolved{
		expr: goName, canon: target.canon, match: "match" + goName,
		pointer: target.pointer, nullSafe: target.nullSafe,
	}
	g.aliasDefs = append(g.aliasDefs, &aliasDef{name: goName, doc: a.Common, target: target})
	g.aliasTypes[name] = r
	return r, nil
}

// resolveOr maps an or-type. Null variants turn the result into a
// protocol.Nullable; a single remaining variant needs no sum type. fixed,
// when set, is the reserved name of the alias being defined.
func (g *generator) resolveOr(t *metamodel.Type, ctx, fixed string, doc metamodel.Common) (resolved, error) {
	var items []metamodel.Type
	nullable := false
	for _, it := range t.Items {
		if it.IsNull() {
			nullable = true
			continue
		}
		items = append(items, it)
	}
	var inner resolved
	switch {
	case len(items) == 0:
		return resolved{}, fmt.Errorf("or-type %q has no non-null variant", ctx)
	case len(items) == 1 && fixed == "":
		var err error
		inner, err = g.resolve(&items[0], ctx)
		if err != nil {
			return resolved{}, err
		}
	default:
		name := fixed
		if name == "" {
			name = g.claimType(ctx)
		}
		d := &orDef{name: name, doc: doc}
		g.orDefs = append(g.orDefs, d)
		seen := map[string]bool{}
		literals := 0
		for i := range items {
			vctx := name
			if items[i].Kind == metamodel.KindLiteral {
				literals++
				vctx = fmt.Sprintf("%sLiteral%d", name, literals)
			}
			v, err := g.resolve(&items[i], vctx)
			if err != nil {
				return resolved{}, err
			}
			key := v.canon + "\x00" + v.match
			if seen[key] {
				continue
			}
			seen[key] = true
			d.variants = append(d.variants, v)
			d.variantTypes = append(d.variantTypes, items[i])
		}
		inner = named(name, false)
	}
	if !nullable {
		return inner, nil
	}
	if fixed != "" {
		return resolved{}, fmt.Errorf("nullable alias %s is not supported", fixed)
	}
	wrapped := inner
	return resolved{
		expr:          "protocol.Nullable[" + inner.expr + "]",
		canon:         "protocol.Nullable[" + inner.canon + "]",
		match:         fmt.Sprintf("func(v jsontext.Value) int { return protocol.MatchOr(v, protocol.MatchNull, %s) }", inner.match),
		nullSafe:      true,
		nullableInner: &wrapped,
	}, nil
}

// resolveTuple maps a tuple whose items share one Go type to a Go array.
func (g *generator) resolveTuple(t *metamodel.Type, ctx string) (resolved, error) {
	var first resolved
	matches := make([]string, len(t.Items))
	for i := range t.Items {
		r, err := g.resolve(&t.Items[i], ctx)
		if err != nil {
			return resolved{}, err
		}
		if i == 0 {
			first = r
		} else if r.canon != first.canon {
			return resolved{}, fmt.Errorf("tuple mixes %s and %s", first.canon, r.canon)
		}
		matches[i] = r.match
	}
	n := len(t.Items)
	return resolved{
		expr:    fmt.Sprintf("[%d]%s", n, first.expr),
		canon:   fmt.Sprintf("[%d]%s", n, first.canon),
		match:   fmt.Sprintf("func(v jsontext.Value) int { return protocol.MatchTuple(v, %s) }", strings.Join(matches, ", ")),
		pointer: true,
	}, nil
}

// resolveAnd maps an intersection of structures to one struct holding the
// properties of all of them.
func (g *generator) resolveAnd(t *metamodel.Type, ctx string) (resolved, error) {
	var props []metamodel.Property
	for _, it := range t.Items {
		s, ok := g.structs[it.Name]
		if it.Kind != metamodel.KindReference || !ok {
			return resolved{}, fmt.Errorf("and-type over %s %q is not supported", it.Kind, it.Name)
		}
		p, err := g.flatten(s, map[string]bool{})
		if err != nil {
			return resolved{}, err
		}
		props = mergeProperties(props, p)
	}
	name := g.claimType(ctx)
	if _, err := g.addStruct(name, metamodel.Common{}, props); err != nil {
		return resolved{}, err
	}
	return named(name, true), nil
}
