package gen

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/phillarmonic/parlando-lsp/internal/metamodel"
)

func (g *generator) emitEnums() (string, error) {
	var b strings.Builder
	for i := range g.m.Enumerations {
		if err := emitEnum(&b, &g.m.Enumerations[i]); err != nil {
			return "", fmt.Errorf("enumeration %s: %w", g.m.Enumerations[i].Name, err)
		}
	}
	return b.String(), nil
}

func emitEnum(b *strings.Builder, e *metamodel.Enumeration) error {
	if e.Type.Kind != metamodel.KindBase {
		return fmt.Errorf("unsupported enum base kind %q", e.Type.Kind)
	}
	base, ok := baseTypes[e.Type.Name]
	if !ok {
		return fmt.Errorf("unknown enum base type %q", e.Type.Name)
	}
	var baseExpr, baseMatch, stringExpr string
	kind := e.Type.Name
	switch kind {
	case metamodel.BaseString:
		baseExpr, baseMatch, stringExpr = "string", "protocol.MatchString", "string(e)"
	case metamodel.BaseInteger:
		baseExpr, baseMatch, stringExpr = "int32", "protocol.MatchInteger", "strconv.FormatInt(int64(e), 10)"
	case metamodel.BaseUinteger:
		baseExpr, baseMatch, stringExpr = "uint32", "protocol.MatchUinteger", "strconv.FormatUint(uint64(e), 10)"
	default:
		return fmt.Errorf("unsupported enum base type %q", e.Type.Name)
	}
	if base.expr != baseExpr {
		return fmt.Errorf("enum base mismatch for %q", e.Type.Name)
	}

	name := exported(e.Name)
	docLines(b, "", e.Documentation, e.Deprecated, e.Proposed)
	fmt.Fprintf(b, "type %s %s\n\n", name, baseExpr)
	b.WriteString("const (\n")
	known := make([]string, 0, len(e.Values))
	seen := map[string]bool{}
	for _, v := range e.Values {
		lit, err := enumLiteral(v.Value, kind == metamodel.BaseString)
		if err != nil {
			return fmt.Errorf("value %s: %w", v.Name, err)
		}
		docLines(b, "\t", v.Documentation, v.Deprecated, v.Proposed)
		constName := name + exported(v.Name)
		fmt.Fprintf(b, "\t%s %s = %s\n", constName, name, lit)
		if !seen[lit] {
			seen[lit] = true
			known = append(known, constName)
		}
	}
	b.WriteString(")\n\n")
	fmt.Fprintf(b, "var known%s = []%s{%s}\n\n", name, name, strings.Join(known, ", "))
	fmt.Fprintf(b, "// Valid reports whether e is one of the values the specification defines.\n")
	if e.SupportsCustomValues {
		b.WriteString("// Other values are allowed: this enumeration supports custom values.\n")
	}
	fmt.Fprintf(b, "func (e %s) Valid() bool { return slices.Contains(known%s, e) }\n\n", name, name)
	fmt.Fprintf(b, "// String returns the enumeration value as a string.\n")
	fmt.Fprintf(b, "func (e %s) String() string { return %s }\n\n", name, stringExpr)
	fmt.Fprintf(b, "func match%s(v jsontext.Value) int { return protocol.MatchEnum(v, %s, known%s) }\n\n", name, baseMatch, name)
	return nil
}

// enumLiteral renders an enumeration value as a Go constant literal.
func enumLiteral(v any, wantString bool) (string, error) {
	switch x := v.(type) {
	case string:
		if !wantString {
			return "", fmt.Errorf("string value %q for integer enumeration", x)
		}
		return strconv.Quote(x), nil
	case int:
		if wantString {
			return "", fmt.Errorf("integer value %d for string enumeration", x)
		}
		return strconv.FormatInt(int64(x), 10), nil
	case int32:
		if wantString {
			return "", fmt.Errorf("integer value %d for string enumeration", x)
		}
		return strconv.FormatInt(int64(x), 10), nil
	case int64:
		if wantString {
			return "", fmt.Errorf("integer value %d for string enumeration", x)
		}
		return strconv.FormatInt(x, 10), nil
	case float64:
		if wantString {
			return "", fmt.Errorf("number value %v for string enumeration", x)
		}
		if x != math.Trunc(x) {
			return "", fmt.Errorf("non-integer value %v", x)
		}
		return strconv.FormatInt(int64(x), 10), nil
	default:
		return "", fmt.Errorf("unsupported enum value type %T", v)
	}
}
