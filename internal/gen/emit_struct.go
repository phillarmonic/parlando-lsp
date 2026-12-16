package gen

import (
	"fmt"
	"strconv"
	"strings"
)

func (g *generator) emitStructures() string {
	var b strings.Builder
	for _, d := range g.structDefs {
		emitStruct(&b, d)
	}
	return b.String()
}

func emitStruct(b *strings.Builder, d *structDef) {
	docLines(b, "", d.doc.Documentation, d.doc.Deprecated, d.doc.Proposed)
	if len(d.fields) == 0 {
		fmt.Fprintf(b, "type %s struct{}\n\n", d.name)
	} else {
		fmt.Fprintf(b, "type %s struct {\n", d.name)
		for i, f := range d.fields {
			if i > 0 && (f.doc.Documentation != "" || f.doc.Deprecated != "" || f.doc.Proposed) {
				b.WriteByte('\n')
			}
			docLines(b, "\t", f.doc.Documentation, f.doc.Deprecated, f.doc.Proposed)
			fmt.Fprintf(b, "\t%s %s `json:%s`\n", f.name, fieldType(f), strconv.Quote(fieldTag(f)))
		}
		b.WriteString("}\n\n")
	}

	emitShape(b, d)
	emitUnmarshal(b, d)
}

func fieldType(f field) string {
	typ := f.typ.expr
	if f.optional && f.typ.pointer {
		typ = "*" + typ
	}
	return typ
}

func fieldTag(f field) string {
	tag := f.json
	if f.optional {
		tag += ",omitzero"
	}
	return tag
}

func emitShape(b *strings.Builder, d *structDef) {
	var required, optional []string
	literals := map[string]string{}
	for _, p := range d.properties {
		if p.Optional {
			optional = append(optional, strconv.Quote(p.Name))
		} else {
			required = append(required, strconv.Quote(p.Name))
		}
		if p.Type.Kind == metamodelKindStringLiteral {
			s, _ := p.Type.Value.(string)
			literals[p.Name] = s
		}
	}
	fmt.Fprintf(b, "var shape%s = protocol.Shape{\n", d.name)
	if len(required) > 0 {
		fmt.Fprintf(b, "\tRequired: []string{%s},\n", strings.Join(required, ", "))
	}
	if len(optional) > 0 {
		fmt.Fprintf(b, "\tOptional: []string{%s},\n", strings.Join(optional, ", "))
	}
	if len(literals) > 0 {
		b.WriteString("\tLiterals: map[string]string{")
		for i, k := range sortedKeys(literals) {
			if i > 0 {
				b.WriteString(", ")
			}
			fmt.Fprintf(b, "%s: %s", strconv.Quote(k), strconv.Quote(literals[k]))
		}
		b.WriteString("},\n")
	}
	b.WriteString("}\n\n")
	fmt.Fprintf(b, "func match%s(v jsontext.Value) int { return protocol.MatchObject(v, &shape%s) }\n\n", d.name, d.name)
}

// metamodelKindStringLiteral mirrors metamodel.KindStringLiteral without
// importing the constant here, keeping the emitter focused on generated text.
const metamodelKindStringLiteral = "stringLiteral"

func emitUnmarshal(b *strings.Builder, d *structDef) {
	fmt.Fprintf(b, "func (x *%s) UnmarshalJSONFrom(dec *jsontext.Decoder) error {\n", d.name)
	b.WriteString("\traw, err := dec.ReadValue()\n")
	b.WriteString("\tif err != nil {\n\t\treturn err\n\t}\n")
	b.WriteString("\tif raw.Kind() != jsontext.KindBeginObject {\n")
	fmt.Fprintf(b, "\t\treturn &json.SemanticError{JSONKind: raw.Kind(), GoType: reflect.TypeFor[%s](), Err: errors.New(\"expected a JSON object\")}\n", d.name)
	b.WriteString("\t}\n")
	b.WriteString("\tvar members map[string]jsontext.Value\n")
	b.WriteString("\tif err := json.Unmarshal(raw, &members); err != nil {\n\t\treturn err\n\t}\n")
	for _, f := range d.fields {
		if !f.optional {
			pointer := jsonPointer(f.json)
			fmt.Fprintf(b, "\tif _, ok := members[%s]; !ok {\n", strconv.Quote(f.json))
			fmt.Fprintf(b, "\t\treturn &json.SemanticError{JSONPointer: jsontext.Pointer(%s), GoType: reflect.TypeFor[%s](), Err: errors.New(%s)}\n",
				strconv.Quote(pointer), d.name, strconv.Quote("missing required member of Go type "+fieldType(f)))
			b.WriteString("\t}\n")
		}
		if !f.typ.nullSafe {
			fmt.Fprintf(b, "\tif value, ok := members[%s]; ok && value.Kind() == jsontext.KindNull {\n", strconv.Quote(f.json))
			fmt.Fprintf(b, "\t\treturn &json.SemanticError{JSONPointer: jsontext.Pointer(%s), JSONKind: jsontext.KindNull, GoType: reflect.TypeFor[%s](), Err: errors.New(\"null is not allowed for this field\")}\n",
				strconv.Quote(jsonPointer(f.json)), fieldType(f))
			b.WriteString("\t}\n")
		}
	}
	fmt.Fprintf(b, "\ttype plain %s\n", d.name)
	b.WriteString("\tvar decoded plain\n")
	b.WriteString("\tif err := json.Unmarshal(raw, &decoded, dec.Options()); err != nil {\n\t\treturn err\n\t}\n")
	fmt.Fprintf(b, "\t*x = %s(decoded)\n", d.name)
	b.WriteString("\treturn nil\n")
	b.WriteString("}\n\n")
}

func jsonPointer(member string) string {
	escaped := strings.ReplaceAll(member, "~", "~0")
	escaped = strings.ReplaceAll(escaped, "/", "~1")
	return "/" + escaped
}
