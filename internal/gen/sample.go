package gen

import (
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/phillarmonic/parlando-lsp/internal/metamodel"
)

// errRecursiveSample means a type has no finite sample without repeating
// itself through required members. Real LSP models have no such cycle except
// the raw JSON aliases, which are sampled directly.
var errRecursiveSample = errors.New("recursive sample")

type sampleBuilder struct {
	g      *generator
	extra  map[string]map[string]bool
	active map[string]bool
}

// sample returns a compact deterministic JSON value for t. Struct fields are
// written in declaration order with only required fields present, so encoding
// the value with json.Deterministic(true) reproduces the same bytes.
func (s *sampleBuilder) sample(t *metamodel.Type) (string, error) {
	switch t.Kind {
	case metamodel.KindBase:
		return sampleBase(t.Name)
	case metamodel.KindReference:
		return s.reference(t.Name)
	case metamodel.KindArray:
		elem, err := s.sample(t.Element)
		if err != nil {
			return "", err
		}
		return "[" + elem + "]", nil
	case metamodel.KindMap:
		value, err := s.sample(t.MapValue)
		if err != nil {
			return "", err
		}
		return `{"k":` + value + "}", nil
	case metamodel.KindTuple:
		items := make([]string, len(t.Items))
		for i := range t.Items {
			item, err := s.sample(&t.Items[i])
			if err != nil {
				return "", err
			}
			items[i] = item
		}
		return "[" + strings.Join(items, ",") + "]", nil
	case metamodel.KindStringLiteral:
		value, _ := t.Value.(string)
		return jsonString(value)
	case metamodel.KindIntegerLiteral:
		return fmt.Sprint(t.Value), nil
	case metamodel.KindBooleanLiteral:
		if value, _ := t.Value.(bool); value {
			return "true", nil
		}
		return "false", nil
	case metamodel.KindLiteral:
		return s.properties("", t.Literal.Properties)
	case metamodel.KindAnd:
		var merged []metamodel.Property
		for i := range t.Items {
			item := &t.Items[i]
			structDef, ok := s.g.structs[item.Name]
			if item.Kind != metamodel.KindReference || !ok {
				return "", fmt.Errorf("and-type over %s %q has no sample", item.Kind, item.Name)
			}
			props, err := s.g.flatten(structDef, map[string]bool{})
			if err != nil {
				return "", err
			}
			merged = mergeProperties(merged, props)
		}
		return s.properties("", merged)
	case metamodel.KindOr:
		for i := range t.Items {
			if t.Items[i].IsNull() {
				continue
			}
			return s.sample(&t.Items[i])
		}
		return "null", nil
	default:
		return "", fmt.Errorf("unsupported type kind %q has no sample", t.Kind)
	}
}

func sampleBase(name string) (string, error) {
	switch name {
	case metamodel.BaseURI, metamodel.BaseDocumentURI:
		return jsonString("file:///x")
	case metamodel.BaseRegExp, metamodel.BaseString:
		return jsonString("x")
	case metamodel.BaseInteger, metamodel.BaseUinteger:
		return "1", nil
	case metamodel.BaseDecimal:
		return "1.5", nil
	case metamodel.BaseBoolean:
		return "true", nil
	case metamodel.BaseNull:
		return "null", nil
	default:
		return "", fmt.Errorf("unknown base type %q has no sample", name)
	}
}

func (s *sampleBuilder) reference(name string) (string, error) {
	switch name {
	case lspAny, lspObject:
		return "{}", nil
	case lspArray:
		return "[]", nil
	}
	key := "ref:" + name
	if s.active[key] {
		return "", errRecursiveSample
	}
	s.active[key] = true
	defer delete(s.active, key)
	if structure, ok := s.g.structs[name]; ok {
		props, err := s.g.flatten(structure, map[string]bool{})
		if err != nil {
			return "", err
		}
		return s.properties(name, props)
	}
	if enumeration, ok := s.g.enums[name]; ok {
		if len(enumeration.Values) == 0 {
			return "", fmt.Errorf("enumeration %s has no values", name)
		}
		return jsonMarshal(enumeration.Values[0].Value)
	}
	if alias, ok := s.g.aliases[name]; ok {
		return s.sample(&alias.Type)
	}
	return "", fmt.Errorf("unknown reference %q has no sample", name)
}

func (s *sampleBuilder) properties(structName string, props []metamodel.Property) (string, error) {
	var b strings.Builder
	b.WriteByte('{')
	first := true
	for i := range props {
		p := &props[i]
		optional := p.Optional
		if optional && !s.extra[structName][p.Name] {
			continue
		}
		value, err := s.sample(&p.Type)
		if err != nil {
			if optional && errors.Is(err, errRecursiveSample) {
				continue
			}
			if optional {
				continue
			}
			return "", err
		}
		key, err := jsonString(p.Name)
		if err != nil {
			return "", err
		}
		if !first {
			b.WriteByte(',')
		}
		first = false
		b.WriteString(key)
		b.WriteByte(':')
		b.WriteString(value)
	}
	b.WriteByte('}')
	return b.String(), nil
}

// leafStruct returns the structure a variant samples directly or through
// arrays and non-or aliases.
func (g *generator) leafStruct(t *metamodel.Type) (string, bool) {
	switch t.Kind {
	case metamodel.KindArray:
		return g.leafStruct(t.Element)
	case metamodel.KindReference:
		if _, ok := g.structs[t.Name]; ok {
			return t.Name, true
		}
		if alias, ok := g.aliases[t.Name]; ok && alias.Type.Kind != metamodel.KindOr {
			return g.leafStruct(&alias.Type)
		}
	}
	return "", false
}

// variantSample builds a member sample, adding optional members that no other
// member of the or-type accepts when that helps distinguish overlapping
// shapes. Optional members shared with another member are omitted so the
// sample does not accidentally satisfy a competing member's required member.
func (g *generator) variantSample(d *orDef, index int, shapes map[string]variantShape) (string, error) {
	extra := map[string]map[string]bool{}
	if name, ok := g.leafStruct(&d.variantTypes[index]); ok {
		shape := shapes[name]
		for field := range shape.optional {
			if field == "" {
				continue
			}
			exclusive := true
			for i := range d.variants {
				if i == index {
					continue
				}
				other, hasOther := g.leafStruct(&d.variantTypes[i])
				if !hasOther {
					continue
				}
				otherShape := shapes[other]
				if otherShape.required[field] || otherShape.optional[field] {
					exclusive = false
					break
				}
			}
			if exclusive {
				if extra[name] == nil {
					extra[name] = map[string]bool{}
				}
				extra[name][field] = true
			}
		}
	}
	s := &sampleBuilder{g: g, extra: extra, active: map[string]bool{}}
	return s.sample(&d.variantTypes[index])
}

func jsonString(value string) (string, error) { return jsonMarshal(value) }

func jsonMarshal(value any) (string, error) {
	data, err := json.Marshal(value)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

type variantShape struct {
	literals map[string]string
	required map[string]bool
	optional map[string]bool
}

func (g *generator) variantShapes() map[string]variantShape {
	shapes := make(map[string]variantShape, len(g.structDefs))
	for _, d := range g.structDefs {
		shape := variantShape{
			literals: map[string]string{},
			required: map[string]bool{},
			optional: map[string]bool{},
		}
		for i := range d.properties {
			p := &d.properties[i]
			if p.Optional {
				shape.optional[p.Name] = true
			} else {
				shape.required[p.Name] = true
			}
			if p.Type.Kind == metamodel.KindStringLiteral {
				value, _ := p.Type.Value.(string)
				shape.literals[p.Name] = value
			}
		}
		shapes[d.name] = shape
	}
	return shapes
}

// ambiguousInput returns an object that matches two struct members of d with
// the same ExactMatch score, together with their member names. It returns
// ok=false when no such pair is found or a member has no finite sample.
func (g *generator) ambiguousInput(d *orDef, samples []string) (string, []string, bool) {
	shapes := g.variantShapes()
	for i := 0; i < len(d.variants); i++ {
		left := shapes[d.variants[i].expr]
		if left.required == nil {
			continue
		}
		leftMembers, leftObject := sampleObjectMembers(samples[i])
		if !leftObject {
			continue
		}
		for j := i + 1; j < len(d.variants); j++ {
			right := shapes[d.variants[j].expr]
			if right.required == nil {
				continue
			}
			rightMembers, rightObject := sampleObjectMembers(samples[j])
			if !rightObject {
				continue
			}
			if shapeExactScore(left) != shapeExactScore(right) {
				continue
			}
			if input, ok := mergeAmbiguous(left, right, leftMembers, rightMembers); ok {
				return input, []string{d.variants[i].expr, d.variants[j].expr}, true
			}
		}
	}
	return "", nil, false
}

func mergeAmbiguous(left, right variantShape, leftSample, rightSample map[string]jsontext.Value) (string, bool) {
	keys := map[string]bool{}
	for key := range left.required {
		keys[key] = true
	}
	for key := range right.required {
		keys[key] = true
	}
	ordered := slices.Sorted(maps.Keys(keys))
	values := make(map[string]jsontext.Value, len(ordered))
	for _, key := range ordered {
		if !left.required[key] && !left.optional[key] {
			return "", false
		}
		if !right.required[key] && !right.optional[key] {
			return "", false
		}
		value, ok := leftSample[key]
		if !ok {
			value, ok = rightSample[key]
		}
		if !ok {
			return "", false
		}
		if !literalAccepts(left.literals, key, value) || !literalAccepts(right.literals, key, value) {
			return "", false
		}
		values[key] = value
	}
	var b strings.Builder
	b.WriteByte('{')
	for i, key := range ordered {
		if i > 0 {
			b.WriteByte(',')
		}
		encodedKey, err := jsonString(key)
		if err != nil {
			return "", false
		}
		b.WriteString(encodedKey)
		b.WriteByte(':')
		b.Write(values[key])
	}
	b.WriteByte('}')
	return b.String(), true
}

// shapeExactScore mirrors protocol.MatchObject's exact score so generated
// ambiguity tests only expect a tie when two shapes really score the same.
func shapeExactScore(shape variantShape) int {
	optional := min(len(shape.optional), 255)
	return (2+len(shape.required))*256 - optional
}

func literalAccepts(literals map[string]string, key string, value jsontext.Value) bool {
	want, ok := literals[key]
	if !ok {
		return true
	}
	var decoded string
	return json.Unmarshal(value, &decoded) == nil && decoded == want
}

func sampleObjectMembers(sample string) (map[string]jsontext.Value, bool) {
	if !strings.HasPrefix(sample, "{") {
		return nil, false
	}
	var members map[string]jsontext.Value
	if err := json.Unmarshal([]byte(sample), &members); err != nil {
		return nil, false
	}
	return members, true
}
