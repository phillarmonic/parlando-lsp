package gen

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

var scalarZeroLiterals = map[string]string{
	"string":  `""`,
	"bool":    "false",
	"int32":   "0",
	"uint32":  "0",
	"float64": "0",
}

var scalarZeroJSON = map[string]string{
	"string":  `""`,
	"bool":    "false",
	"int32":   "0",
	"uint32":  "0",
	"float64": "0",
}

type scalarTestTarget struct {
	structName string
	fieldName  string
	jsonName   string
	typeExpr   string
	zeroExpr   string
	zeroJSON   string
}

type nullableTestTarget struct {
	structName string
	fieldName  string
	jsonName   string
	innerExpr  string
}

func (g *generator) emitTests(version string) (string, error) {
	var b strings.Builder
	fmt.Fprintf(&b, "func TestVersion(t *testing.T) {\n")
	fmt.Fprintf(&b, "\tif Version != %s {\n", strconv.Quote(version))
	b.WriteString("\t\tt.Fatalf(\"Version = %q, want %s\", Version, ")
	b.WriteString(strconv.Quote(version))
	b.WriteString(")\n")
	fmt.Fprintf(&b, "\t}\n}\n\n")

	if target, ok := g.pickOptionalScalar(); ok {
		emitOptionalZeroTest(&b, target)
	}
	if target, ok := g.pickNullable(); ok {
		emitNullableTest(&b, target)
	}
	if g.hasPosition() {
		emitDecodeTest(&b)
	}
	if len(g.orDefs) > 0 {
		if err := g.emitOrTests(&b); err != nil {
			return "", err
		}
	}
	g.emitMethodTests(&b)
	if len(g.delta) > 0 {
		if err := g.emitProfileTests(&b); err != nil {
			return "", err
		}
	}
	return b.String(), nil
}

func (g *generator) emitOrTests(b *strings.Builder) error {
	b.WriteString("func roundTripOrType[T any](t *testing.T, input string) T {\n")
	b.WriteString("\tt.Helper()\n")
	b.WriteString("\tvar value T\n")
	b.WriteString("\tif err := json.Unmarshal([]byte(input), &value); err != nil {\n")
	b.WriteString("\t\tt.Fatalf(\"Unmarshal(%s): %v\", input, err)\n")
	b.WriteString("\t}\n")
	b.WriteString("\tencoded, err := json.Marshal(value, json.Deterministic(true))\n")
	b.WriteString("\tif err != nil {\n\t\tt.Fatalf(\"Marshal: %v\", err)\n\t}\n")
	b.WriteString("\tif string(encoded) != input {\n")
	b.WriteString("\t\tt.Fatalf(\"round trip changed bytes\\nwant %s\\ngot  %s\", input, encoded)\n")
	b.WriteString("\t}\n")
	b.WriteString("\tvar decoded T\n")
	b.WriteString("\tif err := json.Unmarshal(encoded, &decoded); err != nil {\n")
	b.WriteString("\t\tt.Fatalf(\"second Unmarshal: %v\", err)\n")
	b.WriteString("\t}\n")
	b.WriteString("\tagain, err := json.Marshal(decoded, json.Deterministic(true))\n")
	b.WriteString("\tif err != nil {\n\t\tt.Fatalf(\"second Marshal: %v\", err)\n\t}\n")
	b.WriteString("\tif string(again) != string(encoded) {\n")
	b.WriteString("\t\tt.Fatalf(\"second encode differs\\nfirst  %s\\nsecond %s\", encoded, again)\n")
	b.WriteString("\t}\n")
	b.WriteString("\treturn decoded\n")
	b.WriteString("}\n\n")

	samples := make([][]string, len(g.orDefs))
	shapes := g.variantShapes()
	b.WriteString("func TestOrTypeArmsRoundTrip(t *testing.T) {\n")
	for defIndex, d := range g.orDefs {
		exprs := make([]string, len(d.variants))
		for i, v := range d.variants {
			exprs[i] = v.expr
		}
		suffixes := variantSuffixes(exprs)
		samples[defIndex] = make([]string, len(d.variants))
		for i := range d.variants {
			sample, err := g.variantSample(d, i, shapes)
			if errors.Is(err, errRecursiveSample) {
				continue
			}
			if err != nil {
				return fmt.Errorf("or-type %s member %s sample: %w", d.name, d.variants[i].expr, err)
			}
			samples[defIndex][i] = sample
			fmt.Fprintf(b, "\tt.Run(%s, func(t *testing.T) {\n", strconv.Quote(d.name+"/"+suffixes[i]))
			fmt.Fprintf(b, "\t\tvalue := roundTripOrType[%s](t, %s)\n", d.name, strconv.Quote(sample))
			fmt.Fprintf(b, "\t\tif _, ok := value.Value.(%s); !ok {\n", d.variants[i].expr)
			fmt.Fprintf(b, "\t\t\tt.Fatalf(\"decoded member %%T, want %s\", value.Value)\n", d.variants[i].expr)
			b.WriteString("\t\t}\n\t})\n")
		}
	}
	b.WriteString("}\n\n")

	var errorTests strings.Builder
	for defIndex, d := range g.orDefs {
		if !orDefMatchesNull(d) {
			fmt.Fprintf(&errorTests, "\tt.Run(%s, func(t *testing.T) {\n", strconv.Quote(d.name+"/WrongShape"))
			fmt.Fprintf(&errorTests, "\t\tvar value %s\n", d.name)
			errorTests.WriteString("\t\terr := json.Unmarshal([]byte(\"null\"), &value)\n")
			errorTests.WriteString("\t\tvariant, ok := errors.AsType[*protocol.VariantError](err)\n")
			errorTests.WriteString("\t\tif !ok {\n\t\t\tt.Fatalf(\"WrongShape error = %v, want *protocol.VariantError\", err)\n\t\t}\n")
			fmt.Fprintf(&errorTests, "\t\tif variant.Type != %s || variant.Kind != jsontext.KindNull || variant.Member == \"\" {\n", strconv.Quote(d.name))
			errorTests.WriteString("\t\t\tt.Fatalf(\"WrongShape VariantError = %+v\", variant)\n\t\t}\n")
			first := ""
			if len(d.variants) > 0 {
				first = d.variants[0].expr
			}
			fmt.Fprintf(&errorTests, "\t\tif !strings.Contains(err.Error(), %s) || !strings.Contains(err.Error(), %s) {\n", strconv.Quote(d.name), strconv.Quote(first))
			errorTests.WriteString("\t\t\tt.Fatalf(\"WrongShape error does not name type and member: %v\", err)\n\t\t}\n")
			errorTests.WriteString("\t})\n")
		}
		input, members, ok := g.ambiguousInput(d, samples[defIndex])
		if !ok {
			continue
		}
		fmt.Fprintf(&errorTests, "\tt.Run(%s, func(t *testing.T) {\n", strconv.Quote(d.name+"/Ambiguous"))
		fmt.Fprintf(&errorTests, "\t\tvar value %s\n", d.name)
		fmt.Fprintf(&errorTests, "\t\terr := json.Unmarshal([]byte(%s), &value)\n", strconv.Quote(input))
		errorTests.WriteString("\t\tvariant, ok := errors.AsType[*protocol.VariantError](err)\n")
		errorTests.WriteString("\t\tif !ok {\n\t\t\tt.Fatalf(\"Ambiguous error = %v, want *protocol.VariantError\", err)\n\t\t}\n")
		fmt.Fprintf(&errorTests, "\t\tif variant.Type != %s || !variant.Ambiguous || len(variant.Members) < 2 {\n", strconv.Quote(d.name))
		errorTests.WriteString("\t\t\tt.Fatalf(\"Ambiguous VariantError = %+v\", variant)\n\t\t}\n")
		fmt.Fprintf(&errorTests, "\t\tif !strings.Contains(err.Error(), %s) || !strings.Contains(err.Error(), %s) || !strings.Contains(err.Error(), %s) {\n",
			strconv.Quote(d.name), strconv.Quote(members[0]), strconv.Quote(members[1]))
		errorTests.WriteString("\t\t\tt.Fatalf(\"Ambiguous error does not name type and members: %v\", err)\n\t\t}\n")
		errorTests.WriteString("\t})\n")
	}
	if errorTests.Len() > 0 {
		b.WriteString("func TestOrTypeErrors(t *testing.T) {\n")
		b.WriteString(errorTests.String())
		b.WriteString("}\n\n")
	}
	return nil
}

func (g *generator) emitMethodTests(b *strings.Builder) {
	if len(g.methodDefs) == 0 {
		return
	}
	b.WriteString("type requestDescriptorMetadata interface {\n")
	b.WriteString("\tMethod() string\n\tDirection() protocol.Direction\n\tServerCapability() string\n\tClientCapability() string\n")
	b.WriteString("\tRegistrationMethod() string\n\tRuntimeOwned() bool\n\tDynamicRegistrationOnly() bool\n")
	b.WriteString("\tParamsType() reflect.Type\n\tResultType() reflect.Type\n\tPartialResultType() reflect.Type\n\tErrorDataType() reflect.Type\n\tRegistrationOptionsType() reflect.Type\n}\n\n")
	b.WriteString("type notificationDescriptorMetadata interface {\n")
	b.WriteString("\tMethod() string\n\tDirection() protocol.Direction\n\tServerCapability() string\n\tClientCapability() string\n")
	b.WriteString("\tRegistrationMethod() string\n\tRuntimeOwned() bool\n\tDynamicRegistrationOnly() bool\n")
	b.WriteString("\tParamsType() reflect.Type\n\tRegistrationOptionsType() reflect.Type\n}\n\n")

	var requests, notifications []*methodDef
	for _, d := range g.methodDefs {
		if d.notification {
			notifications = append(notifications, d)
		} else {
			requests = append(requests, d)
		}
	}
	if len(requests) > 0 {
		emitRequestDescriptorTest(b, requests)
	}
	if len(notifications) > 0 {
		emitNotificationDescriptorTest(b, notifications)
	}
}

func emitRequestDescriptorTest(b *strings.Builder, defs []*methodDef) {
	b.WriteString("func TestRequestDescriptors(t *testing.T) {\n")
	b.WriteString("\ttests := []struct {\n")
	b.WriteString("\t\tname string\n\t\tdescriptor requestDescriptorMetadata\n\t\tmethod string\n\t\tdirection protocol.Direction\n")
	b.WriteString("\t\tserverCapability string\n\t\tclientCapability string\n\t\tregistrationMethod string\n")
	b.WriteString("\t\truntimeOwned bool\n\t\tdynamicRegistrationOnly bool\n")
	b.WriteString("\t\tparams reflect.Type\n\t\tresult reflect.Type\n\t\tpartialResult reflect.Type\n\t\terrorData reflect.Type\n\t\tregistrationOptions reflect.Type\n")
	b.WriteString("\t}{\n")
	for _, d := range defs {
		fmt.Fprintf(b, "\t\t{\n\t\t\tname: %s,\n\t\t\tdescriptor: %s,\n", strconv.Quote(d.ident), d.ident)
		writeDescriptorMetadataFields(b, d, "\t\t\t")
		fmt.Fprintf(b, "\t\t\tparams: reflect.TypeFor[%s](),\n", d.params.expr)
		fmt.Fprintf(b, "\t\t\tresult: reflect.TypeFor[%s](),\n", d.result.expr)
		writeOptionalTypeField(b, d.partialResult, "partialResult", "\t\t\t")
		writeOptionalTypeField(b, d.errorData, "errorData", "\t\t\t")
		writeOptionalTypeField(b, d.registrationOptions, "registrationOptions", "\t\t\t")
		b.WriteString("\t\t},\n")
	}
	b.WriteString("\t}\n")
	b.WriteString("\tfor _, tt := range tests {\n\t\tt.Run(tt.name, func(t *testing.T) {\n")
	b.WriteString("\t\t\tif tt.descriptor.Method() != tt.method {\n\t\t\t\tt.Errorf(\"Method = %q, want %q\", tt.descriptor.Method(), tt.method)\n\t\t\t}\n")
	b.WriteString("\t\t\tif tt.descriptor.Direction() != tt.direction {\n\t\t\t\tt.Errorf(\"Direction = %q, want %q\", tt.descriptor.Direction(), tt.direction)\n\t\t\t}\n")
	writeDescriptorMetadataChecks(b)
	b.WriteString("\t\t\tif tt.descriptor.ParamsType() != tt.params {\n\t\t\t\tt.Errorf(\"ParamsType = %v, want %v\", tt.descriptor.ParamsType(), tt.params)\n\t\t\t}\n")
	b.WriteString("\t\t\tif tt.descriptor.ResultType() != tt.result {\n\t\t\t\tt.Errorf(\"ResultType = %v, want %v\", tt.descriptor.ResultType(), tt.result)\n\t\t\t}\n")
	b.WriteString("\t\t\tif tt.descriptor.PartialResultType() != tt.partialResult {\n\t\t\t\tt.Errorf(\"PartialResultType = %v, want %v\", tt.descriptor.PartialResultType(), tt.partialResult)\n\t\t\t}\n")
	b.WriteString("\t\t\tif tt.descriptor.ErrorDataType() != tt.errorData {\n\t\t\t\tt.Errorf(\"ErrorDataType = %v, want %v\", tt.descriptor.ErrorDataType(), tt.errorData)\n\t\t\t}\n")
	b.WriteString("\t\t\tif tt.descriptor.RegistrationOptionsType() != tt.registrationOptions {\n\t\t\t\tt.Errorf(\"RegistrationOptionsType = %v, want %v\", tt.descriptor.RegistrationOptionsType(), tt.registrationOptions)\n\t\t\t}\n")
	b.WriteString("\t\t})\n\t}\n}\n\n")
}

func emitNotificationDescriptorTest(b *strings.Builder, defs []*methodDef) {
	b.WriteString("func TestNotificationDescriptors(t *testing.T) {\n")
	b.WriteString("\ttests := []struct {\n")
	b.WriteString("\t\tname string\n\t\tdescriptor notificationDescriptorMetadata\n\t\tmethod string\n\t\tdirection protocol.Direction\n")
	b.WriteString("\t\tserverCapability string\n\t\tclientCapability string\n\t\tregistrationMethod string\n")
	b.WriteString("\t\truntimeOwned bool\n\t\tdynamicRegistrationOnly bool\n")
	b.WriteString("\t\tparams reflect.Type\n\t\tregistrationOptions reflect.Type\n")
	b.WriteString("\t}{\n")
	for _, d := range defs {
		fmt.Fprintf(b, "\t\t{\n\t\t\tname: %s,\n\t\t\tdescriptor: %s,\n", strconv.Quote(d.ident), d.ident)
		writeDescriptorMetadataFields(b, d, "\t\t\t")
		fmt.Fprintf(b, "\t\t\tparams: reflect.TypeFor[%s](),\n", d.params.expr)
		writeOptionalTypeField(b, d.registrationOptions, "registrationOptions", "\t\t\t")
		b.WriteString("\t\t},\n")
	}
	b.WriteString("\t}\n")
	b.WriteString("\tfor _, tt := range tests {\n\t\tt.Run(tt.name, func(t *testing.T) {\n")
	b.WriteString("\t\t\tif tt.descriptor.Method() != tt.method {\n\t\t\t\tt.Errorf(\"Method = %q, want %q\", tt.descriptor.Method(), tt.method)\n\t\t\t}\n")
	b.WriteString("\t\t\tif tt.descriptor.Direction() != tt.direction {\n\t\t\t\tt.Errorf(\"Direction = %q, want %q\", tt.descriptor.Direction(), tt.direction)\n\t\t\t}\n")
	writeDescriptorMetadataChecks(b)
	b.WriteString("\t\t\tif tt.descriptor.ParamsType() != tt.params {\n\t\t\t\tt.Errorf(\"ParamsType = %v, want %v\", tt.descriptor.ParamsType(), tt.params)\n\t\t\t}\n")
	b.WriteString("\t\t\tif tt.descriptor.RegistrationOptionsType() != tt.registrationOptions {\n\t\t\t\tt.Errorf(\"RegistrationOptionsType = %v, want %v\", tt.descriptor.RegistrationOptionsType(), tt.registrationOptions)\n\t\t\t}\n")
	b.WriteString("\t\t})\n\t}\n}\n\n")
}

func writeDescriptorMetadataFields(b *strings.Builder, d *methodDef, indent string) {
	fmt.Fprintf(b, "%smethod: %s,\n", indent, strconv.Quote(d.method))
	fmt.Fprintf(b, "%sdirection: %s,\n", indent, directionExpr(d.direction))
	if d.serverCapability != "" {
		fmt.Fprintf(b, "%sserverCapability: %s,\n", indent, strconv.Quote(d.serverCapability))
	}
	if d.clientCapability != "" {
		fmt.Fprintf(b, "%sclientCapability: %s,\n", indent, strconv.Quote(d.clientCapability))
	}
	if d.registrationMethod != "" {
		fmt.Fprintf(b, "%sregistrationMethod: %s,\n", indent, strconv.Quote(d.registrationMethod))
	}
	if d.runtimeOwned {
		fmt.Fprintf(b, "%sruntimeOwned: true,\n", indent)
	}
	if d.dynamicRegistrationOnly {
		fmt.Fprintf(b, "%sdynamicRegistrationOnly: true,\n", indent)
	}
}

func writeOptionalTypeField(b *strings.Builder, r *resolved, field, indent string) {
	if r != nil {
		fmt.Fprintf(b, "%s%s: reflect.TypeFor[%s](),\n", indent, field, r.expr)
	}
}

func writeDescriptorMetadataChecks(b *strings.Builder) {
	b.WriteString("\t\t\tif tt.descriptor.ServerCapability() != tt.serverCapability {\n\t\t\t\tt.Errorf(\"ServerCapability = %q, want %q\", tt.descriptor.ServerCapability(), tt.serverCapability)\n\t\t\t}\n")
	b.WriteString("\t\t\tif tt.descriptor.ClientCapability() != tt.clientCapability {\n\t\t\t\tt.Errorf(\"ClientCapability = %q, want %q\", tt.descriptor.ClientCapability(), tt.clientCapability)\n\t\t\t}\n")
	b.WriteString("\t\t\tif tt.descriptor.RegistrationMethod() != tt.registrationMethod {\n\t\t\t\tt.Errorf(\"RegistrationMethod = %q, want %q\", tt.descriptor.RegistrationMethod(), tt.registrationMethod)\n\t\t\t}\n")
	b.WriteString("\t\t\tif tt.descriptor.RuntimeOwned() != tt.runtimeOwned {\n\t\t\t\tt.Errorf(\"RuntimeOwned = %v, want %v\", tt.descriptor.RuntimeOwned(), tt.runtimeOwned)\n\t\t\t}\n")
	b.WriteString("\t\t\tif tt.descriptor.DynamicRegistrationOnly() != tt.dynamicRegistrationOnly {\n\t\t\t\tt.Errorf(\"DynamicRegistrationOnly = %v, want %v\", tt.descriptor.DynamicRegistrationOnly(), tt.dynamicRegistrationOnly)\n\t\t\t}\n")
}

func orDefMatchesNull(d *orDef) bool {
	for _, v := range d.variants {
		if strings.Contains(v.match, "MatchAny") || strings.Contains(v.match, "matchLSPAny") {
			return true
		}
	}
	return false
}

func (g *generator) pickOptionalScalar() (scalarTestTarget, bool) {
	// Prefer SignatureInformation.activeParameter (3.17) and
	// SignatureHelp.activeSignature so the test names an LSP field directly.
	candidates := []struct{ structName, fieldName string }{
		{"SignatureInformation", "ActiveParameter"},
		{"SignatureHelp", "ActiveSignature"},
	}
	for _, c := range candidates {
		if target, ok := g.optionalScalarField(c.structName, c.fieldName); ok {
			return target, true
		}
	}
	return scalarTestTarget{}, false
}

func (g *generator) optionalScalarField(structName, fieldName string) (scalarTestTarget, bool) {
	for _, d := range g.structDefs {
		if d.name != structName {
			continue
		}
		for _, f := range d.fields {
			if f.name != fieldName || !f.optional || !f.typ.pointer {
				continue
			}
			zero, ok := scalarZeroLiterals[f.typ.expr]
			if !ok {
				continue
			}
			zeroJSON, ok := scalarZeroJSON[f.typ.expr]
			if !ok {
				continue
			}
			return scalarTestTarget{
				structName: d.name, fieldName: f.name, jsonName: f.json,
				typeExpr: f.typ.expr, zeroExpr: zero, zeroJSON: zeroJSON,
			}, true
		}
	}
	return scalarTestTarget{}, false
}

func (g *generator) pickNullable() (nullableTestTarget, bool) {
	candidates := []struct{ structName, fieldName string }{
		{"SignatureInformation", "ActiveParameter"},
		{"InitializeParams", "RootPath"},
	}
	for _, c := range candidates {
		if target, ok := g.nullableField(c.structName, c.fieldName); ok {
			return target, true
		}
	}
	for _, d := range g.structDefs {
		for _, f := range d.fields {
			if !f.optional || f.typ.nullableInner == nil {
				continue
			}
			if _, ok := scalarZeroLiterals[f.typ.nullableInner.expr]; !ok {
				continue
			}
			return nullableTestTarget{
				structName: d.name, fieldName: f.name, jsonName: f.json,
				innerExpr: f.typ.nullableInner.expr,
			}, true
		}
	}
	return nullableTestTarget{}, false
}

func (g *generator) nullableField(structName, fieldName string) (nullableTestTarget, bool) {
	for _, d := range g.structDefs {
		if d.name != structName {
			continue
		}
		for _, f := range d.fields {
			if f.name != fieldName || !f.optional || f.typ.nullableInner == nil {
				continue
			}
			if _, ok := scalarZeroLiterals[f.typ.nullableInner.expr]; !ok {
				continue
			}
			return nullableTestTarget{
				structName: d.name, fieldName: f.name, jsonName: f.json,
				innerExpr: f.typ.nullableInner.expr,
			}, true
		}
	}
	return nullableTestTarget{}, false
}

func emitOptionalZeroTest(b *strings.Builder, t scalarTestTarget) {
	fmt.Fprintf(b, "func TestOptionalZeroRoundTrip(t *testing.T) {\n")
	fmt.Fprintf(b, "\tvalue := %s{%s: new(%s(%s))}\n", t.structName, t.fieldName, t.typeExpr, t.zeroExpr)
	fmt.Fprintf(b, "\tencoded, err := json.Marshal(value)\n")
	fmt.Fprintf(b, "\tif err != nil {\n\t\tt.Fatalf(\"Marshal: %%v\", err)\n\t}\n")
	fmt.Fprintf(b, "\tif !bytes.Contains(encoded, []byte(%s)) {\n", strconv.Quote(`"`+t.jsonName+`":`+t.zeroJSON))
	fmt.Fprintf(b, "\t\tt.Fatalf(\"encoded %%s does not contain %s\", encoded)\n", t.jsonName)
	fmt.Fprintf(b, "\t}\n")
	fmt.Fprintf(b, "\tvar decoded %s\n", t.structName)
	fmt.Fprintf(b, "\tif err := json.Unmarshal(encoded, &decoded); err != nil {\n\t\tt.Fatalf(\"Unmarshal: %%v\", err)\n\t}\n")
	fmt.Fprintf(b, "\tif decoded.%s == nil || *decoded.%s != %s {\n", t.fieldName, t.fieldName, t.zeroExpr)
	fmt.Fprintf(b, "\t\tt.Fatalf(\"decoded %s = %%v, want present zero\", decoded.%s)\n", t.fieldName, t.fieldName)
	fmt.Fprintf(b, "\t}\n")
	fmt.Fprintf(b, "\tabsent, err := json.Marshal(%s{})\n", t.structName)
	fmt.Fprintf(b, "\tif err != nil {\n\t\tt.Fatalf(\"Marshal absent: %%v\", err)\n\t}\n")
	fmt.Fprintf(b, "\tif bytes.Contains(absent, []byte(%s)) {\n", strconv.Quote(`"`+t.jsonName+`"`))
	fmt.Fprintf(b, "\t\tt.Fatalf(\"absent value was not omitted: %%s\", absent)\n")
	fmt.Fprintf(b, "\t}\n}\n\n")
}

func emitNullableTest(b *strings.Builder, t nullableTestTarget) {
	fmt.Fprintf(b, "func TestNullableStates(t *testing.T) {\n")
	fmt.Fprintf(b, "\tvar zero %s\n", t.innerExpr)
	fmt.Fprintf(b, "\tabsent, err := json.Marshal(%s{})\n", t.structName)
	fmt.Fprintf(b, "\tif err != nil {\n\t\tt.Fatalf(\"Marshal absent: %%v\", err)\n\t}\n")
	fmt.Fprintf(b, "\tif bytes.Contains(absent, []byte(%s)) {\n", strconv.Quote(`"`+t.jsonName+`"`))
	fmt.Fprintf(b, "\t\tt.Fatalf(\"absent nullable field was not omitted: %%s\", absent)\n")
	fmt.Fprintf(b, "\t}\n")
	fmt.Fprintf(b, "\tvar decodedAbsent %s\n", t.structName)
	fmt.Fprintf(b, "\tif err := json.Unmarshal(absent, &decodedAbsent); err != nil {\n\t\tt.Fatalf(\"Unmarshal absent: %%v\", err)\n\t}\n")
	fmt.Fprintf(b, "\tif !decodedAbsent.%s.IsAbsent() {\n\t\tt.Fatalf(\"decoded state = %%v, want absent\", decodedAbsent.%s.State())\n\t}\n", t.fieldName, t.fieldName)

	fmt.Fprintf(b, "\texplicitNull, err := json.Marshal(%s{%s: protocol.NullOf[%s]()})\n", t.structName, t.fieldName, t.innerExpr)
	fmt.Fprintf(b, "\tif err != nil {\n\t\tt.Fatalf(\"Marshal null: %%v\", err)\n\t}\n")
	fmt.Fprintf(b, "\tif !bytes.Contains(explicitNull, []byte(%s)) {\n", strconv.Quote(`"`+t.jsonName+`":null`))
	fmt.Fprintf(b, "\t\tt.Fatalf(\"explicit null was not encoded: %%s\", explicitNull)\n")
	fmt.Fprintf(b, "\t}\n")
	fmt.Fprintf(b, "\tvar decodedNull %s\n", t.structName)
	fmt.Fprintf(b, "\tif err := json.Unmarshal(explicitNull, &decodedNull); err != nil {\n\t\tt.Fatalf(\"Unmarshal null: %%v\", err)\n\t}\n")
	fmt.Fprintf(b, "\tif !decodedNull.%s.IsNull() || decodedNull.%s.IsAbsent() {\n\t\tt.Fatalf(\"decoded state = %%v, want explicit null\", decodedNull.%s.State())\n\t}\n", t.fieldName, t.fieldName, t.fieldName)

	fmt.Fprintf(b, "\tvalue, err := json.Marshal(%s{%s: protocol.Some(zero)})\n", t.structName, t.fieldName)
	fmt.Fprintf(b, "\tif err != nil {\n\t\tt.Fatalf(\"Marshal value: %%v\", err)\n\t}\n")
	fmt.Fprintf(b, "\tif !bytes.Contains(value, []byte(%s)) || bytes.Contains(value, []byte(%s)) {\n", strconv.Quote(`"`+t.jsonName+`":`), strconv.Quote(`"`+t.jsonName+`":null`))
	fmt.Fprintf(b, "\t\tt.Fatalf(\"nullable value was not encoded distinguishably: %%s\", value)\n")
	fmt.Fprintf(b, "\t}\n")
	fmt.Fprintf(b, "\tvar decodedValue %s\n", t.structName)
	fmt.Fprintf(b, "\tif err := json.Unmarshal(value, &decodedValue); err != nil {\n\t\tt.Fatalf(\"Unmarshal value: %%v\", err)\n\t}\n")
	fmt.Fprintf(b, "\tgot, ok := decodedValue.%s.Get()\n", t.fieldName)
	fmt.Fprintf(b, "\tif !ok || got != zero {\n\t\tt.Fatalf(\"decoded value = %%v, ok = %%v, want zero value\", got, ok)\n\t}\n")
	fmt.Fprintf(b, "}\n\n")
}

func (g *generator) hasPosition() bool {
	for _, d := range g.structDefs {
		if d.name != "Position" {
			continue
		}
		hasLine, hasCharacter := false, false
		for _, f := range d.fields {
			if f.name == "Line" && f.json == "line" {
				hasLine = true
			}
			if f.name == "Character" && f.json == "character" {
				hasCharacter = true
			}
		}
		return hasLine && hasCharacter
	}
	return false
}

func emitDecodeTest(b *strings.Builder) {
	b.WriteString("func TestDecodeUnknownAndRequiredMembers(t *testing.T) {\n")
	b.WriteString("\tvar position Position\n")
	b.WriteString("\tif err := json.Unmarshal([]byte(`{\"line\":1,\"character\":2,\"extra\":true}`), &position); err != nil {\n")
	b.WriteString("\t\tt.Fatalf(\"Unmarshal with unknown member: %v\", err)\n\t}\n")
	b.WriteString("\tif position.Line != 1 || position.Character != 2 {\n")
	b.WriteString("\t\tt.Fatalf(\"decoded position = %+v\", position)\n\t}\n")
	b.WriteString("\tencoded, err := json.Marshal(position)\n")
	b.WriteString("\tif err != nil {\n\t\tt.Fatalf(\"Marshal: %v\", err)\n\t}\n")
	b.WriteString("\tif bytes.Contains(encoded, []byte(`\"extra\"`)) {\n")
	b.WriteString("\t\tt.Fatalf(\"unknown member survived typed decode: %s\", encoded)\n\t}\n")
	b.WriteString("\tif err := json.Unmarshal([]byte(`{\"line\":1,\"character\":2,\"extra\":true}`), &position, json.RejectUnknownMembers(true)); err == nil {\n")
	b.WriteString("\t\tt.Fatal(\"strict decode accepted an unknown member\")\n\t}\n")
	b.WriteString("\tvar missing Position\n")
	b.WriteString("\terr = json.Unmarshal([]byte(`{\"character\":2}`), &missing)\n")
	b.WriteString("\tif err == nil {\n\t\tt.Fatal(\"decode accepted a missing required member\")\n\t}\n")
	b.WriteString("\tif _, ok := errors.AsType[*json.SemanticError](err); !ok {\n\t\tt.Fatalf(\"missing member error type = %T, want *json.SemanticError\", err)\n\t}\n")
	b.WriteString("\tif !bytes.Contains([]byte(err.Error()), []byte(\"line\")) {\n\t\tt.Fatalf(\"missing member error does not name the member: %v\", err)\n\t}\n")
	b.WriteString("\tvar wrongKind Position\n")
	b.WriteString("\terr = json.Unmarshal([]byte(`{\"line\":\"one\",\"character\":2}`), &wrongKind)\n")
	b.WriteString("\tif err == nil {\n\t\tt.Fatal(\"decode accepted a wrong JSON kind\")\n\t}\n")
	b.WriteString("\tif _, ok := errors.AsType[*json.SemanticError](err); !ok {\n\t\tt.Fatalf(\"wrong kind error type = %T, want *json.SemanticError\", err)\n\t}\n")
	b.WriteString("\tvar wrongNull Position\n")
	b.WriteString("\terr = json.Unmarshal([]byte(`{\"line\":null,\"character\":2}`), &wrongNull)\n")
	b.WriteString("\tif err == nil {\n\t\tt.Fatal(\"decode accepted null for a non-nullable field\")\n\t}\n")
	b.WriteString("\tif _, ok := errors.AsType[*json.SemanticError](err); !ok {\n\t\tt.Fatalf(\"null error type = %T, want *json.SemanticError\", err)\n\t}\n")
	b.WriteString("}\n\n")
}
