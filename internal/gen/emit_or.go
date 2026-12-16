package gen

import (
	"fmt"
	"strconv"
	"strings"
)

func (g *generator) emitOrTypes() string {
	var b strings.Builder
	for _, d := range g.orDefs {
		emitOr(&b, d)
	}
	return b.String()
}

func emitOr(b *strings.Builder, d *orDef) {
	exprs := make([]string, len(d.variants))
	members := make([]string, len(d.variants))
	matches := make([]string, len(d.variants))
	for i, v := range d.variants {
		exprs[i] = v.expr
		members[i] = strconv.Quote(v.expr)
		matches[i] = v.match
	}
	docLines(b, "", d.doc.Documentation, d.doc.Deprecated, d.doc.Proposed)
	if d.doc.Documentation != "" {
		b.WriteString("//\n")
	}
	fmt.Fprintf(b, "// %s holds one of: %s.\n", d.name, strings.Join(exprs, ", "))
	fmt.Fprintf(b, "// The zero value holds nothing and is omitted from optional fields.\n")
	fmt.Fprintf(b, "type %s struct {\n\tValue any\n}\n\n", d.name)
	fmt.Fprintf(b, "// IsZero reports whether no member is set.\nfunc (o %s) IsZero() bool { return o.Value == nil }\n\n", d.name)
	suffixes := variantSuffixes(exprs)
	emitOrConstructors(b, d, exprs, suffixes)

	fmt.Fprintf(b, "// MarshalJSONTo encodes the member held in Value.\n")
	fmt.Fprintf(b, "func (o %s) MarshalJSONTo(enc *jsontext.Encoder) error {\n", d.name)
	fmt.Fprintf(b, "\tswitch o.Value.(type) {\n\tcase %s:\n\t\treturn json.MarshalEncode(enc, o.Value)\n\t}\n", strings.Join(uniqueStrings(exprs), ", "))
	fmt.Fprintf(b, "\treturn &protocol.VariantError{Type: %s, Value: o.Value}\n}\n\n", strconv.Quote(d.name))

	fmt.Fprintf(b, "// UnmarshalJSONFrom decodes the member that uniquely best fits the JSON value.\n")
	fmt.Fprintf(b, "func (o *%s) UnmarshalJSONFrom(dec *jsontext.Decoder) error {\n", d.name)
	b.WriteString("\tv, err := dec.ReadValue()\n\tif err != nil {\n\t\treturn err\n\t}\n")
	fmt.Fprintf(b, "\tindex, matchErr := protocol.ResolveVariant(v, %s, []string{%s}, variants%s()...)\n",
		strconv.Quote(d.name), strings.Join(members, ", "), d.name)
	b.WriteString("\tif matchErr != nil {\n\t\treturn matchErr\n\t}\n")
	b.WriteString("\tswitch index {\n")
	for i, v := range d.variants {
		fmt.Fprintf(b, "\tcase %d:\n\t\tvar x %s\n", i, v.expr)
		b.WriteString("\t\tif decodeErr := json.Unmarshal(v, &x, dec.Options()); decodeErr != nil {\n")
		fmt.Fprintf(b, "\t\t\treturn &protocol.VariantError{Type: %s, Member: %s, Members: []string{%s}, Cause: decodeErr}\n",
			strconv.Quote(d.name), members[i], members[i])
		b.WriteString("\t\t}\n\t\to.Value = x\n")
	}
	b.WriteString("\t}\n\treturn nil\n}\n\n")

	fmt.Fprintf(b, "func variants%s() []protocol.Matcher {\n\treturn []protocol.Matcher{\n", d.name)
	for _, m := range matches {
		fmt.Fprintf(b, "\t\t%s,\n", m)
	}
	b.WriteString("\t}\n}\n\n")
	fmt.Fprintf(b, "func match%s(v jsontext.Value) int { return protocol.MatchOr(v, variants%s()...) }\n\n", d.name, d.name)
}

func emitOrConstructors(b *strings.Builder, d *orDef, exprs, suffixes []string) {
	for i, expr := range exprs {
		ctor := "New" + d.name + "From" + suffixes[i]
		fmt.Fprintf(b, "// %s returns a %s holding value.\n", ctor, d.name)
		fmt.Fprintf(b, "func %s(value %s) %s { return %s{Value: value} }\n\n", ctor, expr, d.name, d.name)
	}
}

func variantSuffixes(exprs []string) []string {
	used := map[string]bool{}
	out := make([]string, len(exprs))
	for i, expr := range exprs {
		suffix := constructorSuffix(expr)
		base := suffix
		for n := 2; used[suffix]; n++ {
			suffix = fmt.Sprintf("%s%d", base, n)
		}
		used[suffix] = true
		out[i] = suffix
	}
	return out
}

func uniqueStrings(values []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(values))
	for _, value := range values {
		if seen[value] {
			continue
		}
		seen[value] = true
		out = append(out, value)
	}
	return out
}
