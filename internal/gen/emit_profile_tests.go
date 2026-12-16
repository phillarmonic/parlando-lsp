package gen

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/phillarmonic/parlando-lsp/internal/metamodel"
)

type profileMethodSample struct {
	name    string
	sample  string
	newType string
	oldType string
}

func (g *generator) emitProfileTests(b *strings.Builder) error {
	capabilities, fixtures, err := g.profileCapabilityFixtures()
	if err != nil {
		return err
	}
	b.WriteString("func profileEncode(t *testing.T, value any, profile protocol.Profile, caps *ClientCapabilities) ([]byte, error) {\n")
	b.WriteString("\tt.Helper()\n")
	b.WriteString("\tbefore, err := json.Marshal(value, json.Deterministic(true))\n")
	b.WriteString("\tif err != nil {\n\t\tt.Fatalf(\"default Marshal before profile encode: %v\", err)\n\t}\n")
	b.WriteString("\tencoded, encodeErr := json.Marshal(value, json.WithMarshalers(ProfileMarshalers(profile, caps)))\n")
	b.WriteString("\tafter, afterErr := json.Marshal(value, json.Deterministic(true))\n")
	b.WriteString("\tif afterErr != nil {\n\t\tt.Fatalf(\"default Marshal after profile encode: %v\", afterErr)\n\t}\n")
	b.WriteString("\tif !bytes.Equal(before, after) {\n\t\tt.Fatalf(\"profile encoding mutated input\\nbefore %s\\nafter  %s\", before, after)\n\t}\n")
	b.WriteString("\treturn encoded, encodeErr\n}\n\n")
	b.WriteString("func decodeStrictProfile[T any](t *testing.T, data []byte) T {\n")
	b.WriteString("\tt.Helper()\n")
	b.WriteString("\tvar value T\n")
	b.WriteString("\tif err := json.Unmarshal(data, &value, json.RejectUnknownMembers(true)); err != nil {\n")
	b.WriteString("\t\tt.Fatalf(\"strict decode into %T failed for %s: %v\", value, data, err)\n\t}\n")
	b.WriteString("\treturn value\n}\n\n")

	if len(fixtures) > 0 {
		b.WriteString("var profileCapabilityFixtures = map[string]string{\n")
		for _, path := range capabilities {
			fmt.Fprintf(b, "\t%s: %s,\n", strconv.Quote(path), strconv.Quote(fixtures[path]))
		}
		b.WriteString("}\n\n")
		b.WriteString("func profileCapabilities(t *testing.T, path string) *ClientCapabilities {\n")
		b.WriteString("\tt.Helper()\n")
		b.WriteString("\traw, ok := profileCapabilityFixtures[path]\n")
		b.WriteString("\tif !ok {\n\t\tt.Fatalf(\"no capability fixture for %q\", path)\n\t}\n")
		b.WriteString("\tvar caps ClientCapabilities\n")
		b.WriteString("\tif err := json.Unmarshal([]byte(raw), &caps); err != nil {\n")
		b.WriteString("\t\tt.Fatalf(\"decode capability fixture %q: %v\", path, err)\n\t}\n")
		b.WriteString("\treturn &caps\n}\n\n")
	}

	if err := g.emitProfileDeltaTests(b, capabilities); err != nil {
		return err
	}
	if err := g.emitProfileMethodSampleTests(b); err != nil {
		return err
	}
	g.emitProfileMethodGatingTests(b)
	return nil
}

func (g *generator) profileCapabilityFixtures() ([]string, map[string]string, error) {
	set := map[string]bool{}
	for _, caseEntry := range reviewedGating {
		if caseEntry.ClientCapability != "" {
			set[caseEntry.ClientCapability] = true
		}
	}
	paths := make([]string, 0, len(set))
	for path := range set {
		paths = append(paths, path)
	}
	slices.Sort(paths)
	fixtures := make(map[string]string, len(paths))
	for _, path := range paths {
		steps, err := resolveCapabilityPath(g, path)
		if err != nil {
			return nil, nil, err
		}
		leaf := steps[len(steps)-1].LeafType
		if leaf == nil {
			return nil, nil, fmt.Errorf("capability path %q has no leaf type", path)
		}
		leafJSON, sampleErr := sampleType(g, leaf, nil)
		if sampleErr != nil {
			return nil, nil, fmt.Errorf("sample capability leaf %q: %w", path, sampleErr)
		}
		segments := strings.Split(path, ".")
		nested := leafJSON
		for _, segment := range slices.Backward(segments) {
			nested = "{" + strconv.Quote(segment) + ":" + nested + "}"
		}
		fixtures[path] = nested
	}
	return paths, fixtures, nil
}

func (g *generator) emitProfileDeltaTests(b *strings.Builder, capabilities []string) error {
	b.WriteString("func TestProfile317DeltaOracle(t *testing.T) {\n")
	for _, entry := range g.delta {
		if entry.Kind == deltaMethodAdded {
			continue
		}
		gate := reviewedGating[entry.Key]
		switch entry.Kind {
		case deltaPropertyAdded:
			rawName, ok := rawStructName(g, entry.Structure)
			if !ok {
				return fmt.Errorf("profile tests: structure %s not found", entry.Structure)
			}
			sample, err := sampleType(g, &metamodel.Type{Kind: metamodel.KindReference, Name: rawName}, map[string]map[string]bool{rawName: {entry.JSONName: true}})
			if err != nil {
				return fmt.Errorf("profile tests: sample %s.%s: %w", entry.Structure, entry.JSONName, err)
			}
			fmt.Fprintf(b, "\tt.Run(%s, func(t *testing.T) {\n", strconv.Quote(entry.Key))
			fmt.Fprintf(b, "\t\tvar value %s\n", entry.Structure)
			writeUnmarshalSample(b, "\t\t", sample)
			b.WriteString("\t\tencoded317, err := profileEncode(t, value, protocol.Profile317, nil)\n")
			b.WriteString("\t\tif err != nil {\n\t\t\tt.Fatalf(\"Profile317 encode: %v\", err)\n\t\t}\n")
			fmt.Fprintf(b, "\t\t_ = decodeStrictProfile[%s](t, encoded317)\n", qualifyTypeExpr(entry.OldType))
			writePropertyGatingChecks(b, "\t\t", entry, gate, capabilities)
			b.WriteString("\t})\n")
		case deltaUnionArmAdded:
			if err := g.emitUnionArmDeltaTest(b, entry, gate, capabilities); err != nil {
				return err
			}
		}
	}
	b.WriteString("}\n\n")
	return nil
}

func writeUnmarshalSample(b *strings.Builder, indent, sample string) {
	fmt.Fprintf(b, "%sif err := json.Unmarshal([]byte(%s), &value); err != nil {\n", indent, strconv.Quote(sample))
	fmt.Fprintf(b, "%s\tt.Fatalf(\"Unmarshal sample: %%v\", err)\n%s}\n", indent, indent)
}

func writePropertyGatingChecks(b *strings.Builder, indent string, entry deltaEntry, gate gatingEntry, capabilities []string) {
	key := strconv.Quote(string('"') + entry.JSONName + string('"') + ":")
	fmt.Fprintf(b, "%swithout, err := profileEncode(t, value, protocol.ProfileCompatible, nil)\n", indent)
	fmt.Fprintf(b, "%sif err != nil {\n%s\tt.Fatalf(\"ProfileCompatible without capability: %%v\", err)\n%s}\n", indent, indent, indent)
	fmt.Fprintf(b, "%sif bytes.Contains(without, []byte(%s)) {\n%s\tt.Fatalf(\"ProfileCompatible without capability emitted %s: %%s\", without)\n%s}\n", indent, key, indent, entry.JSONName, indent)
	if gate.ClientCapability != "" {
		fmt.Fprintf(b, "%swithCaps, err := profileEncode(t, value, protocol.ProfileCompatible, profileCapabilities(t, %s))\n", indent, strconv.Quote(gate.ClientCapability))
		fmt.Fprintf(b, "%sif err != nil {\n%s\tt.Fatalf(\"ProfileCompatible with capability: %%v\", err)\n%s}\n", indent, indent, indent)
		fmt.Fprintf(b, "%sif !bytes.Contains(withCaps, []byte(%s)) {\n%s\tt.Fatalf(\"ProfileCompatible with capability omitted %s: %%s\", withCaps)\n%s}\n", indent, key, indent, entry.JSONName, indent)
	} else if len(capabilities) > 0 {
		fmt.Fprintf(b, "%swithCaps, err := profileEncode(t, value, protocol.ProfileCompatible, profileCapabilities(t, %s))\n", indent, strconv.Quote(capabilities[0]))
		fmt.Fprintf(b, "%sif err != nil {\n%s\tt.Fatalf(\"ProfileCompatible with unrelated capability: %%v\", err)\n%s}\n", indent, indent, indent)
		fmt.Fprintf(b, "%sif bytes.Contains(withCaps, []byte(%s)) {\n%s\tt.Fatalf(\"ungated addition emitted %s: %%s\", withCaps)\n%s}\n", indent, key, indent, entry.JSONName, indent)
	}
}

func (g *generator) emitUnionArmDeltaTest(b *strings.Builder, entry deltaEntry, gate gatingEntry, capabilities []string) error {
	switch {
	case entry.Arm == "MarkupContent":
		return g.emitMarkupDowngradeTest(b, entry, gate)
	case entry.Arm == "null":
		return g.emitNullOmitTest(b, entry, gate)
	case entry.Alias != "":
		return g.emitAliasArmErrorTest(b, entry, gate, capabilities)
	default:
		return g.emitStructArmErrorTest(b, entry, gate, capabilities)
	}
}

func (g *generator) emitMarkupDowngradeTest(b *strings.Builder, entry deltaEntry, gate gatingEntry) error {
	structDef := findStructDef(g.structDefs, entry.Structure)
	if structDef == nil {
		return fmt.Errorf("profile tests: structure %s not found", entry.Structure)
	}
	field := findFieldDef(structDef, entry.JSONName)
	if field == nil {
		return fmt.Errorf("profile tests: field %s.%s not found", entry.Structure, entry.JSONName)
	}
	rawName, _ := rawStructName(g, entry.Structure)
	sample, err := sampleType(g, &metamodel.Type{Kind: metamodel.KindReference, Name: rawName}, nil)
	if err != nil {
		return err
	}
	fmt.Fprintf(b, "\tt.Run(%s, func(t *testing.T) {\n", strconv.Quote(entry.Key))
	fmt.Fprintf(b, "\t\tvar value %s\n", entry.Structure)
	writeUnmarshalSample(b, "\t\t", sample)
	fmt.Fprintf(b, "\t\tvalue.%s = %s{Value: MarkupContent{Kind: \"markdown\", Value: \"profile markup\"}}\n", field.name, field.typ.expr)
	b.WriteString("\t\tencoded317, err := profileEncode(t, value, protocol.Profile317, nil)\n")
	b.WriteString("\t\tif err != nil {\n\t\t\tt.Fatalf(\"Profile317 encode: %v\", err)\n\t\t}\n")
	b.WriteString("\t\tif !bytes.Contains(encoded317, []byte(\"profile markup\")) || bytes.Contains(encoded317, []byte(\"markdown\")) {\n")
	b.WriteString("\t\t\tt.Fatalf(\"Profile317 did not downgrade MarkupContent: %s\", encoded317)\n\t\t}\n")
	b.WriteString("\t\t_ = decodeStrictProfile[lsp317.Diagnostic](t, encoded317)\n")
	b.WriteString("\t\twithout, err := profileEncode(t, value, protocol.ProfileCompatible, nil)\n")
	b.WriteString("\t\tif err != nil {\n\t\t\tt.Fatalf(\"ProfileCompatible without capability: %v\", err)\n\t\t}\n")
	b.WriteString("\t\tif !bytes.Contains(without, []byte(\"profile markup\")) || bytes.Contains(without, []byte(\"markdown\")) {\n")
	b.WriteString("\t\t\tt.Fatalf(\"ProfileCompatible without capability did not downgrade MarkupContent: %s\", without)\n\t\t}\n")
	fmt.Fprintf(b, "\t\twithCaps, err := profileEncode(t, value, protocol.ProfileCompatible, profileCapabilities(t, %s))\n", strconv.Quote(gate.ClientCapability))
	b.WriteString("\t\tif err != nil {\n\t\t\tt.Fatalf(\"ProfileCompatible with capability: %v\", err)\n\t\t}\n")
	b.WriteString("\t\tif !bytes.Contains(withCaps, []byte(\"markdown\")) {\n")
	b.WriteString("\t\t\tt.Fatalf(\"ProfileCompatible with capability did not emit MarkupContent: %s\", withCaps)\n\t\t}\n")
	b.WriteString("\t})\n")
	return nil
}

func (g *generator) emitNullOmitTest(b *strings.Builder, entry deltaEntry, gate gatingEntry) error {
	structDef := findStructDef(g.structDefs, entry.Structure)
	if structDef == nil {
		return fmt.Errorf("profile tests: structure %s not found", entry.Structure)
	}
	field := findFieldDef(structDef, entry.JSONName)
	if field == nil {
		return fmt.Errorf("profile tests: field %s.%s not found", entry.Structure, entry.JSONName)
	}
	rawName, _ := rawStructName(g, entry.Structure)
	sample, err := sampleType(g, &metamodel.Type{Kind: metamodel.KindReference, Name: rawName}, nil)
	if err != nil {
		return err
	}
	fmt.Fprintf(b, "\tt.Run(%s, func(t *testing.T) {\n", strconv.Quote(entry.Key))
	fmt.Fprintf(b, "\t\tvar value %s\n", entry.Structure)
	writeUnmarshalSample(b, "\t\t", sample)
	fmt.Fprintf(b, "\t\tvalue.%s = protocol.NullOf[uint32]()\n", field.name)
	b.WriteString("\t\tencoded317, err := profileEncode(t, value, protocol.Profile317, nil)\n")
	b.WriteString("\t\tif err != nil {\n\t\t\tt.Fatalf(\"Profile317 encode: %v\", err)\n\t\t}\n")
	b.WriteString("\t\tif bytes.Contains(encoded317, []byte(\"activeParameter\")) {\n\t\t\tt.Fatalf(\"Profile317 did not omit null activeParameter: %s\", encoded317)\n\t\t}\n")
	fmt.Fprintf(b, "\t\t_ = decodeStrictProfile[%s](t, encoded317)\n", qualifyTypeExpr(entry.OldType))
	b.WriteString("\t\twithout, err := profileEncode(t, value, protocol.ProfileCompatible, nil)\n")
	b.WriteString("\t\tif err != nil {\n\t\t\tt.Fatalf(\"ProfileCompatible without capability: %v\", err)\n\t\t}\n")
	b.WriteString("\t\tif bytes.Contains(without, []byte(\"activeParameter\")) {\n\t\t\tt.Fatalf(\"ProfileCompatible without capability did not omit null activeParameter: %s\", without)\n\t\t}\n")
	fmt.Fprintf(b, "\t\twithCaps, err := profileEncode(t, value, protocol.ProfileCompatible, profileCapabilities(t, %s))\n", strconv.Quote(gate.ClientCapability))
	b.WriteString("\t\tif err != nil {\n\t\t\tt.Fatalf(\"ProfileCompatible with capability: %v\", err)\n\t\t}\n")
	b.WriteString("\t\tif !bytes.Contains(withCaps, []byte(\"activeParameter\")) || !bytes.Contains(withCaps, []byte(\"null\")) {\n")
	b.WriteString("\t\t\tt.Fatalf(\"ProfileCompatible with capability did not emit null activeParameter: %s\", withCaps)\n\t\t}\n")
	b.WriteString("\t})\n")
	return nil
}

func (g *generator) emitStructArmErrorTest(b *strings.Builder, entry deltaEntry, gate gatingEntry, capabilities []string) error {
	structDef := findStructDef(g.structDefs, entry.Structure)
	if structDef == nil {
		return fmt.Errorf("profile tests: structure %s not found", entry.Structure)
	}
	field := findFieldDef(structDef, entry.JSONName)
	if field == nil {
		return fmt.Errorf("profile tests: field %s.%s not found", entry.Structure, entry.JSONName)
	}
	rawName, _ := rawStructName(g, entry.Structure)
	outerSample, err := sampleType(g, &metamodel.Type{Kind: metamodel.KindReference, Name: rawName}, nil)
	if err != nil {
		return err
	}
	armRaw, ok := rawStructName(g, entry.Arm)
	if !ok {
		return fmt.Errorf("profile tests: arm type %s not found", entry.Arm)
	}
	armSample, err := sampleType(g, &metamodel.Type{Kind: metamodel.KindReference, Name: armRaw}, nil)
	if err != nil {
		return err
	}
	fmt.Fprintf(b, "\tt.Run(%s, func(t *testing.T) {\n", strconv.Quote(entry.Key))
	fmt.Fprintf(b, "\t\tvar value %s\n", entry.Structure)
	writeUnmarshalSample(b, "\t\t", outerSample)
	fmt.Fprintf(b, "\t\tvar arm %s\n", entry.Arm)
	fmt.Fprintf(b, "\t\tif err := json.Unmarshal([]byte(%s), &arm); err != nil {\n", strconv.Quote(armSample))
	b.WriteString("\t\t\tt.Fatalf(\"Unmarshal arm sample: %v\", err)\n\t\t}\n")
	if elem, sliceOK := strings.CutPrefix(field.typ.expr, "[]"); sliceOK {
		fmt.Fprintf(b, "\t\tvalue.%s = []%s{{Value: arm}}\n", field.name, elem)
	} else {
		fmt.Fprintf(b, "\t\tvalue.%s = %s{Value: arm}\n", field.name, field.typ.expr)
	}
	writeProfileErrorChecks(b, "\t\t", entry.Structure, entry.JSONName, entry.Arm, gate, capabilities)
	if _, oldStructOK := g.baseline.structs[entry.OldType]; oldStructOK {
		oldSample, oldErr := sampleType(g.baseline, &metamodel.Type{Kind: metamodel.KindReference, Name: entry.OldType}, nil)
		if oldErr != nil {
			return oldErr
		}
		fmt.Fprintf(b, "\t\tvar oldValue %s\n", entry.Structure)
		fmt.Fprintf(b, "\t\tif err := json.Unmarshal([]byte(%s), &oldValue); err != nil {\n", strconv.Quote(oldSample))
		b.WriteString("\t\t\tt.Fatalf(\"Unmarshal old sample: %v\", err)\n\t\t}\n")
	} else {
		fmt.Fprintf(b, "\t\tvar oldValue %s\n", entry.Structure)
		fmt.Fprintf(b, "\t\tif err := json.Unmarshal([]byte(%s), &oldValue); err != nil {\n", strconv.Quote(outerSample))
		b.WriteString("\t\t\tt.Fatalf(\"Unmarshal old sample: %v\", err)\n\t\t}\n")
	}
	b.WriteString("\t\toldEncoded, err := profileEncode(t, oldValue, protocol.Profile317, nil)\n")
	b.WriteString("\t\tif err != nil {\n\t\t\tt.Fatalf(\"Profile317 old-arm encode: %v\", err)\n\t\t}\n")
	fmt.Fprintf(b, "\t\t_ = decodeStrictProfile[%s](t, oldEncoded)\n", qualifyTypeExpr(entry.OldType))
	b.WriteString("\t})\n")
	return nil
}

func (g *generator) emitAliasArmErrorTest(b *strings.Builder, entry deltaEntry, gate gatingEntry, capabilities []string) error {
	alias, ok := g.aliases[rawAliasName(g, entry.Alias)]
	if !ok {
		return fmt.Errorf("profile tests: alias %s not found", entry.Alias)
	}
	reportSample, err := sampleType(g, &alias.Type, nil)
	if err != nil {
		return err
	}
	partialRaw, ok := rawStructName(g, "DocumentDiagnosticReportPartialResult")
	if !ok {
		return errors.New("profile tests: DocumentDiagnosticReportPartialResult not found")
	}
	partialSample, err := sampleType(g, &metamodel.Type{Kind: metamodel.KindReference, Name: partialRaw}, nil)
	if err != nil {
		return err
	}
	fmt.Fprintf(b, "\tt.Run(%s, func(t *testing.T) {\n", strconv.Quote(entry.Key))
	fmt.Fprintf(b, "\t\tvar report %s\n", entry.Arm)
	fmt.Fprintf(b, "\t\tif err := json.Unmarshal([]byte(%s), &report); err != nil {\n", strconv.Quote(reportSample))
	b.WriteString("\t\t\tt.Fatalf(\"Unmarshal report sample: %v\", err)\n\t\t}\n")
	fmt.Fprintf(b, "\t\tvalue := %s{Value: report}\n", entry.Alias)
	writeProfileErrorChecks(b, "\t\t", entry.Alias, entry.JSONName, entry.Arm, gate, capabilities)
	fmt.Fprintf(b, "\t\tvar oldValue %s\n", entry.Alias)
	fmt.Fprintf(b, "\t\tif err := json.Unmarshal([]byte(%s), &oldValue); err != nil {\n", strconv.Quote(partialSample))
	b.WriteString("\t\t\tt.Fatalf(\"Unmarshal old partial-report sample: %v\", err)\n\t\t}\n")
	b.WriteString("\t\toldEncoded, err := profileEncode(t, oldValue, protocol.Profile317, nil)\n")
	b.WriteString("\t\tif err != nil {\n\t\t\tt.Fatalf(\"Profile317 old-arm encode: %v\", err)\n\t\t}\n")
	fmt.Fprintf(b, "\t\t_ = decodeStrictProfile[%s](t, oldEncoded)\n", qualifyTypeExpr(entry.OldType))
	b.WriteString("\t})\n")
	return nil
}

func writeProfileErrorChecks(b *strings.Builder, indent, owner, fieldName, arm string, gate gatingEntry, capabilities []string) {
	checkErr := func(profileExpr, capsExpr, wantProfile string) {
		fmt.Fprintf(b, "%s_, err := profileEncode(t, value, %s, %s)\n", indent, profileExpr, capsExpr)
		fmt.Fprintf(b, "%sprofileErr, ok := errors.AsType[*protocol.ProfileError](err)\n", indent)
		fmt.Fprintf(b, "%sif !ok {\n%s\tt.Fatalf(\"profile encode error = %%v, want *protocol.ProfileError\", err)\n%s}\n", indent, indent, indent)
		fmt.Fprintf(b, "%sif profileErr.Profile != %s || profileErr.Type != %s || profileErr.Field != %s {\n", indent, wantProfile, strconv.Quote(owner), strconv.Quote(fieldName))
		fmt.Fprintf(b, "%s\tt.Fatalf(\"ProfileError = %%+v\", profileErr)\n%s}\n", indent, indent)
		fmt.Fprintf(b, "%sif !strings.Contains(err.Error(), %s) || !strings.Contains(err.Error(), %s) || !strings.Contains(err.Error(), %s) {\n", indent, strconv.Quote(owner), strconv.Quote(fieldName), strconv.Quote(arm))
		fmt.Fprintf(b, "%s\tt.Fatalf(\"error does not name type, field, value type and profile: %%v\", err)\n%s}\n", indent, indent)
	}
	checkErr("protocol.Profile317", "nil", "protocol.Profile317")
	fmt.Fprintf(b, "%s_, compatErr := profileEncode(t, value, protocol.ProfileCompatible, nil)\n", indent)
	fmt.Fprintf(b, "%scompatProfileErr, ok := errors.AsType[*protocol.ProfileError](compatErr)\n", indent)
	fmt.Fprintf(b, "%sif !ok || compatProfileErr.Profile != protocol.ProfileCompatible {\n%s\tt.Fatalf(\"ProfileCompatible without capability error = %%v, want compatible ProfileError\", compatErr)\n%s}\n", indent, indent, indent)
	if gate.ClientCapability != "" {
		fmt.Fprintf(b, "%swithCaps, err := profileEncode(t, value, protocol.ProfileCompatible, profileCapabilities(t, %s))\n", indent, strconv.Quote(gate.ClientCapability))
		fmt.Fprintf(b, "%sif err != nil {\n%s\tt.Fatalf(\"ProfileCompatible with capability: %%v\", err)\n%s}\n", indent, indent, indent)
		fmt.Fprintf(b, "%sif len(withCaps) == 0 {\n%s\tt.Fatal(\"ProfileCompatible with capability emitted nothing\")\n%s}\n", indent, indent, indent)
	} else if len(capabilities) > 0 {
		fmt.Fprintf(b, "%swithCaps, err := profileEncode(t, value, protocol.ProfileCompatible, profileCapabilities(t, %s))\n", indent, strconv.Quote(capabilities[0]))
		fmt.Fprintf(b, "%sif err == nil {\n%s\tt.Fatalf(\"ungated union arm encoded under compatible: %%s\", withCaps)\n%s}\n", indent, indent, indent)
	}
}

func (g *generator) emitProfileMethodSampleTests(b *strings.Builder) error {
	if g.baseline == nil {
		return nil
	}
	oldRequests := map[string]*metamodel.Request{}
	for i := range g.baseline.m.Requests {
		r := &g.baseline.m.Requests[i]
		oldRequests[r.Method] = r
	}
	oldNotifications := map[string]*metamodel.Notification{}
	for i := range g.baseline.m.Notifications {
		n := &g.baseline.m.Notifications[i]
		oldNotifications[n.Method] = n
	}
	oldDefs := map[string]*methodDef{}
	for _, d := range g.baseline.methodDefs {
		oldDefs[d.method] = d
	}
	var samples []profileMethodSample
	for _, d := range g.methodDefs {
		old, ok := oldDefs[d.method]
		if !ok {
			continue
		}
		if d.notification {
			oldN := oldNotifications[d.method]
			if oldN == nil {
				continue
			}
			sample, err := methodTypeSample(g.baseline, oldN.Params)
			if err != nil {
				return fmt.Errorf("profile method sample %s params: %w", d.method, err)
			}
			samples = append(samples, profileMethodSample{
				name: "notification/" + d.method + "/params", sample: sample,
				newType: d.params.expr, oldType: old.params.expr,
			})
			continue
		}
		oldR := oldRequests[d.method]
		if oldR == nil {
			continue
		}
		paramSample, err := methodTypeSample(g.baseline, oldR.Params)
		if err != nil {
			return fmt.Errorf("profile method sample %s params: %w", d.method, err)
		}
		samples = append(samples, profileMethodSample{
			name: "request/" + d.method + "/params", sample: paramSample,
			newType: d.params.expr, oldType: old.params.expr,
		})
		resultSample, err := methodTypeSample(g.baseline, oldR.Result)
		if err != nil {
			return fmt.Errorf("profile method sample %s result: %w", d.method, err)
		}
		samples = append(samples, profileMethodSample{
			name: "request/" + d.method + "/result", sample: resultSample,
			newType: d.result.expr, oldType: old.result.expr,
		})
	}
	b.WriteString("var profileMethodSamples = []struct {\n")
	b.WriteString("\tname string\n\tsample string\n\trun func(*testing.T, string)\n")
	b.WriteString("}{\n")
	for _, sample := range samples {
		fmt.Fprintf(b, "\t{\n\t\tname: %s,\n\t\tsample: %s,\n", strconv.Quote(sample.name), strconv.Quote(sample.sample))
		b.WriteString("\t\trun: func(t *testing.T, sample string) {\n")
		b.WriteString("\t\t\tt.Helper()\n")
		fmt.Fprintf(b, "\t\t\tvar value %s\n", sample.newType)
		b.WriteString("\t\t\tif err := json.Unmarshal([]byte(sample), &value); err != nil {\n")
		b.WriteString("\t\t\t\tt.Fatalf(\"Unmarshal sample: %v\", err)\n\t\t\t}\n")
		b.WriteString("\t\t\tencoded, err := profileEncode(t, value, protocol.Profile317, nil)\n")
		b.WriteString("\t\t\tif err != nil {\n\t\t\t\tt.Fatalf(\"Profile317 encode: %v\", err)\n\t\t\t}\n")
		fmt.Fprintf(b, "\t\t\t_ = decodeStrictProfile[%s](t, encoded)\n", qualifyTypeExpr(sample.oldType))
		b.WriteString("\t\t},\n\t},\n")
	}
	b.WriteString("}\n\n")
	b.WriteString("func TestProfile317MethodSamplesOracle(t *testing.T) {\n")
	b.WriteString("\tfor _, tt := range profileMethodSamples {\n")
	b.WriteString("\t\tt.Run(tt.name, func(t *testing.T) { tt.run(t, tt.sample) })\n")
	b.WriteString("\t}\n}\n\n")
	return nil
}

func methodTypeSample(g *generator, t *metamodel.Type) (string, error) {
	if t == nil {
		return "{}", nil
	}
	if t.Kind == metamodel.KindOr {
		if sample, ok := matchingOrDefVariantSample(g, t); ok {
			return sample, nil
		}
		for i := range t.Items {
			if t.Items[i].IsNull() {
				continue
			}
			if sample, ok := aliasVariantSample(g, &t.Items[i]); ok {
				return sample, nil
			}
			break
		}
	}
	if sample, ok := aliasVariantSample(g, t); ok {
		return sample, nil
	}
	return sampleType(g, t, nil)
}

func matchingOrDefVariantSample(g *generator, t *metamodel.Type) (string, bool) {
	var nonNull []metamodel.Type
	for i := range t.Items {
		if !t.Items[i].IsNull() {
			nonNull = append(nonNull, t.Items[i])
		}
	}
	if len(nonNull) < 2 {
		return "", false
	}
	for _, d := range g.orDefs {
		if len(d.variantTypes) != len(nonNull) {
			continue
		}
		match := true
		for i := range nonNull {
			if simpleTypeKey(&d.variantTypes[i]) != simpleTypeKey(&nonNull[i]) {
				match = false
				break
			}
		}
		if !match {
			continue
		}
		sample, err := g.variantSample(d, 0, g.variantShapes())
		if err != nil {
			return "", false
		}
		return sample, true
	}
	return "", false
}

func simpleTypeKey(t *metamodel.Type) string {
	switch t.Kind {
	case metamodel.KindBase, metamodel.KindReference:
		return string(t.Kind) + ":" + t.Name
	case metamodel.KindArray:
		return "[]" + simpleTypeKey(t.Element)
	case metamodel.KindMap:
		return "map[" + simpleTypeKey(t.Key) + "]" + simpleTypeKey(t.MapValue)
	case metamodel.KindLiteral:
		var parts []string
		for i := range t.Literal.Properties {
			p := &t.Literal.Properties[i]
			parts = append(parts, fmt.Sprintf("%s:%t:%s", p.Name, p.Optional, simpleTypeKey(&p.Type)))
		}
		return "literal{" + strings.Join(parts, ";") + "}"
	case metamodel.KindOr, metamodel.KindAnd, metamodel.KindTuple:
		parts := make([]string, len(t.Items))
		for i := range t.Items {
			parts[i] = simpleTypeKey(&t.Items[i])
		}
		return string(t.Kind) + "[" + strings.Join(parts, ",") + "]"
	}
	return string(t.Kind)
}

func aliasVariantSample(g *generator, t *metamodel.Type) (string, bool) {
	if t.Kind != metamodel.KindReference {
		return "", false
	}
	a, ok := g.aliases[t.Name]
	if !ok || a.Type.Kind != metamodel.KindOr {
		return "", false
	}
	d := findOrDef(g.orDefs, exported(t.Name))
	if d == nil || len(d.variants) == 0 {
		return "", false
	}
	sample, err := g.variantSample(d, 0, g.variantShapes())
	if err != nil {
		return "", false
	}
	return sample, true
}

func (g *generator) emitProfileMethodGatingTests(b *strings.Builder) {
	var methods []deltaEntry
	for _, e := range g.delta {
		if e.Kind == deltaMethodAdded {
			methods = append(methods, e)
		}
	}
	if len(methods) == 0 {
		return
	}
	b.WriteString("func TestProfileMethodGating(t *testing.T) {\n")
	for _, entry := range methods {
		gate := reviewedGating[entry.Key]
		fmt.Fprintf(b, "\tt.Run(%s, func(t *testing.T) {\n", strconv.Quote(entry.Key))
		if gate.ClientCapability != "" {
			fmt.Fprintf(b, "\t\tcaps := profileCapabilities(t, %s)\n", strconv.Quote(gate.ClientCapability))
			fmt.Fprintf(b, "\t\tif ProfileMethodAllowed(protocol.Profile317, caps, %s) {\n\t\t\tt.Fatal(\"Profile317 allowed new method\")\n\t\t}\n", strconv.Quote(entry.Method))
			fmt.Fprintf(b, "\t\tif !ProfileMethodAllowed(protocol.ProfileCompatible, caps, %s) {\n\t\t\tt.Fatal(\"ProfileCompatible with capability rejected method\")\n\t\t}\n", strconv.Quote(entry.Method))
			b.WriteString("\t\tif ProfileMethodAllowed(protocol.ProfileCompatible, nil, " + strconv.Quote(entry.Method) + ") {\n\t\t\tt.Fatal(\"ProfileCompatible without capability allowed method\")\n\t\t}\n")
		} else {
			b.WriteString("\t\tif ProfileMethodAllowed(protocol.ProfileCompatible, nil, " + strconv.Quote(entry.Method) + ") {\n\t\t\tt.Fatal(\"ProfileCompatible allowed ungated method\")\n\t\t}\n")
		}
		fmt.Fprintf(b, "\t\tif !ProfileMethodAllowed(protocol.Profile318, nil, %s) {\n\t\t\tt.Fatal(\"Profile318 rejected method\")\n\t\t}\n", strconv.Quote(entry.Method))
		b.WriteString("\t})\n")
	}
	b.WriteString("\tif !ProfileMethodAllowed(protocol.Profile317, nil, \"textDocument/hover\") {\n\t\tt.Fatal(\"Profile317 rejected 3.17 method\")\n\t}\n")
	b.WriteString("\tif !ProfileMethodAllowed(protocol.ProfileCompatible, nil, \"textDocument/hover\") {\n\t\tt.Fatal(\"ProfileCompatible rejected 3.17 method\")\n\t}\n")
	b.WriteString("}\n\n")
}

func rawStructName(g *generator, goName string) (string, bool) {
	for name := range g.structs {
		if exported(name) == goName {
			return name, true
		}
	}
	return "", false
}

func rawAliasName(g *generator, goName string) string {
	for name := range g.aliases {
		if exported(name) == goName {
			return name
		}
	}
	return goName
}

func sampleType(g *generator, t *metamodel.Type, extra map[string]map[string]bool) (string, error) {
	sb := &sampleBuilder{g: g, extra: extra, active: map[string]bool{}}
	return sb.sample(t)
}

func qualifyTypeExpr(expr string) string {
	var b strings.Builder
	for i := 0; i < len(expr); {
		c := expr[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '_' {
			start := i
			for i < len(expr) {
				ch := expr[i]
				if (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') || ch == '_' {
					i++
					continue
				}
				break
			}
			token := expr[start:i]
			previousDot := start > 0 && expr[start-1] == '.'
			if previousDot || token == "protocol" || isBasicTypeToken(token) {
				b.WriteString(token)
			} else {
				b.WriteString("lsp317.")
				b.WriteString(token)
			}
			continue
		}
		b.WriteByte(c)
		i++
	}
	return b.String()
}

func isBasicTypeToken(token string) bool {
	switch token {
	case "string", "bool", "int", "int32", "int64", "uint32", "float64", "byte", "rune", "error", "any":
		return true
	default:
		return false
	}
}
