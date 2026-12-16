package gen

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// emitProfile generates profile_gen.go for lsp318. It emits caller-specified
// marshalers for json.WithMarshalers that omit disallowed 3.18 properties,
// downgrade widened unions where documented, and return typed ProfileErrors
// for values with no 3.17 representation.
func (g *generator) emitProfile() (string, error) {
	structEntries := map[string][]deltaEntry{}
	aliasEntries := map[string][]deltaEntry{}
	var methodEntries []deltaEntry
	for _, e := range g.delta {
		switch e.Kind {
		case deltaPropertyAdded, deltaUnionArmAdded:
			if e.Structure != "" {
				structEntries[e.Structure] = append(structEntries[e.Structure], e)
			} else if e.Alias != "" {
				aliasEntries[e.Alias] = append(aliasEntries[e.Alias], e)
			}
		case deltaMethodAdded:
			methodEntries = append(methodEntries, e)
		default:
			return "", fmt.Errorf("profile emitter: unsupported delta kind %q", e.Kind)
		}
	}
	for name := range structEntries {
		if findStructDef(g.structDefs, name) == nil {
			return "", fmt.Errorf("profile emitter: structure %s not found", name)
		}
	}
	for name := range aliasEntries {
		if !hasOrDef(g.orDefs, name) {
			return "", fmt.Errorf("profile emitter: or-type alias %s not found", name)
		}
	}

	// Collect and resolve every capability path used by the delta entries.
	capabilitySet := map[string]bool{}
	for _, e := range g.delta {
		entry, ok := reviewedGating[e.Key]
		if !ok {
			return "", fmt.Errorf("delta entry %s has no reviewed gating decision", e.Key)
		}
		if entry.ClientCapability != "" {
			capabilitySet[entry.ClientCapability] = true
		}
	}
	capabilities := mapsKeys(capabilitySet)
	slices.Sort(capabilities)
	capabilitySteps := make(map[string][]capabilityStep, len(capabilities))
	for _, path := range capabilities {
		steps, err := resolveCapabilityPath(g, path)
		if err != nil {
			return "", err
		}
		capabilitySteps[path] = steps
	}

	targetNames := make([]string, 0, len(structEntries)+len(aliasEntries))
	for name := range structEntries {
		targetNames = append(targetNames, name)
	}
	for name := range aliasEntries {
		targetNames = append(targetNames, name)
	}
	slices.Sort(targetNames)

	var b strings.Builder
	b.WriteString("// Profile encoding for LSP 3.17 and capability-gated compatible sessions.\n\n")
	b.WriteString("type profileEncoder struct {\n\tprofile protocol.Profile\n\tcaps    *ClientCapabilities\n}\n\n")
	b.WriteString("func (p profileEncoder) allows(capability string) bool {\n")
	b.WriteString("\tswitch p.profile {\n")
	b.WriteString("\tcase protocol.Profile318:\n\t\treturn true\n")
	b.WriteString("\tcase protocol.Profile317:\n\t\treturn false\n")
	b.WriteString("\tcase protocol.ProfileCompatible:\n")
	b.WriteString("\t\treturn capability != \"\" && capabilityPresent(p.caps, capability)\n")
	b.WriteString("\tdefault:\n\t\treturn false\n\t}\n}\n\n")

	emitCapabilityPresent(&b, capabilities, capabilitySteps)

	for _, name := range targetNames {
		if _, ok := structEntries[name]; ok {
			fmt.Fprintf(&b, "type profile%s %s\n\n", name, name)
		}
	}

	for _, name := range targetNames {
		if entries, ok := structEntries[name]; ok {
			if err := g.emitStructProfileMarshaler(&b, name, entries); err != nil {
				return "", err
			}
			continue
		}
		if err := g.emitAliasProfileMarshaler(&b, name, aliasEntries[name]); err != nil {
			return "", err
		}
	}

	b.WriteString("// ProfileMarshalers returns the caller-specified marshalers for\n")
	b.WriteString("// encoding/json/v2 json.WithMarshalers under profile. Profile318 needs no\n")
	b.WriteString("// overrides and returns nil. caps supplies the negotiated client\n")
	b.WriteString("// capabilities for ProfileCompatible.\n")
	b.WriteString("func ProfileMarshalers(profile protocol.Profile, caps *ClientCapabilities) *json.Marshalers {\n")
	b.WriteString("\tif profile != protocol.Profile317 && profile != protocol.ProfileCompatible {\n")
	b.WriteString("\t\treturn nil\n\t}\n")
	b.WriteString("\tp := profileEncoder{profile: profile, caps: caps}\n")
	if len(targetNames) == 0 {
		b.WriteString("\treturn nil\n}\n\n")
	} else {
		b.WriteString("\treturn json.JoinMarshalers(\n")
		for _, name := range targetNames {
			fmt.Fprintf(&b, "\t\tjson.MarshalToFunc[%s](func(enc *jsontext.Encoder, x %s) error {\n\t\t\treturn p.marshal%s(enc, x)\n\t\t}),\n", name, name, name)
			fmt.Fprintf(&b, "\t\tjson.MarshalToFunc[*%s](func(enc *jsontext.Encoder, x *%s) error {\n\t\t\tif x == nil {\n\t\t\t\treturn enc.WriteToken(jsontext.Null)\n\t\t\t}\n\t\t\treturn p.marshal%s(enc, *x)\n\t\t}),\n", name, name, name)
		}
		b.WriteString("\t)\n}\n\n")
	}

	if len(methodEntries) > 0 {
		emitProfileMethodAllowed(&b, methodEntries)
	}
	return b.String(), nil
}

func emitCapabilityPresent(b *strings.Builder, paths []string, steps map[string][]capabilityStep) {
	b.WriteString("func capabilityPresent(caps *ClientCapabilities, path string) bool {\n")
	b.WriteString("\tif caps == nil {\n\t\treturn false\n\t}\n")
	b.WriteString("\tswitch path {\n")
	for _, path := range paths {
		fmt.Fprintf(b, "\tcase %s:\n\t\treturn %s\n", strconv.Quote(path), capabilityExpression(steps[path]))
	}
	b.WriteString("\tdefault:\n\t\treturn false\n\t}\n}\n\n")
}

func capabilityExpression(steps []capabilityStep) string {
	current := "caps"
	var conditions []string
	for i, step := range steps {
		field := current + "." + step.FieldName
		if step.Pointer {
			conditions = append(conditions, field+" != nil")
		}
		if i == len(steps)-1 {
			if step.LeafBool {
				if step.Pointer {
					conditions = append(conditions, "*"+field)
				} else {
					conditions = append(conditions, field)
				}
			}
			break
		}
		current = field
	}
	if len(conditions) == 0 {
		return "true"
	}
	return strings.Join(conditions, " && ")
}

func (g *generator) emitStructProfileMarshaler(b *strings.Builder, name string, entries []deltaEntry) error {
	structDef := findStructDef(g.structDefs, name)
	if structDef == nil {
		return fmt.Errorf("profile emitter: structure %s not found", name)
	}
	fmt.Fprintf(b, "func (p profileEncoder) marshal%s(enc *jsontext.Encoder, x %s) error {\n", name, name)
	fmt.Fprintf(b, "\tw := profile%s(x)\n", name)
	for _, entry := range entries {
		fieldDef := findFieldDef(structDef, entry.JSONName)
		if fieldDef == nil {
			return fmt.Errorf("profile emitter: field %s.%s not found", name, entry.JSONName)
		}
		gating, ok := reviewedGating[entry.Key]
		if !ok {
			return fmt.Errorf("profile emitter: delta entry %s has no reviewed gating decision", entry.Key)
		}
		capability := gating.ClientCapability
		if entry.Kind == deltaPropertyAdded {
			fmt.Fprintf(b, "\tif !p.allows(%s) {\n", strconv.Quote(capability))
			fmt.Fprintf(b, "\t\tvar zero %s\n", fieldType(*fieldDef))
			fmt.Fprintf(b, "\t\tw.%s = zero\n", fieldDef.name)
			b.WriteString("\t}\n")
			continue
		}
		if err := g.emitUnionArmProfileCheck(b, name, entry, fieldDef, capability); err != nil {
			return err
		}
	}
	b.WriteString("\treturn json.MarshalEncode(enc, w)\n}\n\n")
	return nil
}

func (g *generator) emitUnionArmProfileCheck(b *strings.Builder, owner string, entry deltaEntry, fieldDef *field, capability string) error {
	switch entry.Arm {
	case "MarkupContent":
		orDef := findOrDef(g.orDefs, fieldDef.typ.expr)
		if orDef == nil {
			return fmt.Errorf("profile emitter: %s.%s is not an or-type", owner, entry.JSONName)
		}
		fmt.Fprintf(b, "\tif !p.allows(%s) {\n", strconv.Quote(capability))
		fmt.Fprintf(b, "\t\tif markup, ok := w.%s.Value.(MarkupContent); ok {\n", fieldDef.name)
		fmt.Fprintf(b, "\t\t\tw.%s = %s{Value: markup.Value}\n", fieldDef.name, fieldDef.typ.expr)
		b.WriteString("\t\t}\n\t}\n")
		return nil
	case "null":
		if fieldDef.typ.nullableInner == nil {
			return fmt.Errorf("profile emitter: %s.%s is not nullable", owner, entry.JSONName)
		}
		fmt.Fprintf(b, "\tif !p.allows(%s) && w.%s.IsNull() {\n", strconv.Quote(capability), fieldDef.name)
		fmt.Fprintf(b, "\t\tw.%s = %s{}\n", fieldDef.name, fieldType(*fieldDef))
		b.WriteString("\t}\n")
		return nil
	default:
		fmt.Fprintf(b, "\tif !p.allows(%s) {\n", strconv.Quote(capability))
		if elem, sliceOK := strings.CutPrefix(fieldDef.typ.expr, "[]"); sliceOK {
			if findOrDef(g.orDefs, elem) == nil {
				return fmt.Errorf("profile emitter: %s.%s element is not an or-type", owner, entry.JSONName)
			}
			fmt.Fprintf(b, "\t\tfor _, item := range w.%s {\n", fieldDef.name)
			fmt.Fprintf(b, "\t\t\tif _, ok := item.Value.(%s); ok {\n", entry.Arm)
			writeProfileErrorReturn(b, "\t\t\t\t", owner, entry.JSONName, entry.Arm)
			b.WriteString("\t\t\t}\n\t\t}\n")
		} else {
			if findOrDef(g.orDefs, fieldDef.typ.expr) == nil {
				return fmt.Errorf("profile emitter: %s.%s is not an or-type", owner, entry.JSONName)
			}
			fmt.Fprintf(b, "\t\tif _, ok := w.%s.Value.(%s); ok {\n", fieldDef.name, entry.Arm)
			writeProfileErrorReturn(b, "\t\t\t", owner, entry.JSONName, entry.Arm)
			b.WriteString("\t\t}\n")
		}
		b.WriteString("\t}\n")
		return nil
	}
}

func (g *generator) emitAliasProfileMarshaler(b *strings.Builder, name string, entries []deltaEntry) error {
	fmt.Fprintf(b, "func (p profileEncoder) marshal%s(enc *jsontext.Encoder, x %s) error {\n", name, name)
	for _, entry := range entries {
		gating, ok := reviewedGating[entry.Key]
		if !ok {
			return fmt.Errorf("profile emitter: delta entry %s has no reviewed gating decision", entry.Key)
		}
		fmt.Fprintf(b, "\tif !p.allows(%s) {\n", strconv.Quote(gating.ClientCapability))
		fmt.Fprintf(b, "\t\tif _, ok := x.Value.(%s); ok {\n", entry.Arm)
		writeProfileErrorReturn(b, "\t\t\t", name, entry.JSONName, entry.Arm)
		b.WriteString("\t\t}\n\t}\n")
	}
	fmt.Fprintf(b, "\treturn x.MarshalJSONTo(enc)\n}\n\n")
	return nil
}

func writeProfileErrorReturn(b *strings.Builder, indent, owner, fieldName, valueType string) {
	reason := valueType + " has no LSP 3.17 representation"
	fmt.Fprintf(b, "%sreturn &protocol.ProfileError{Profile: p.profile, Type: %s, Field: %s, ValueType: %s, Reason: %s}\n",
		indent, strconv.Quote(owner), strconv.Quote(fieldName), strconv.Quote(valueType), strconv.Quote(reason))
}

func emitProfileMethodAllowed(b *strings.Builder, methods []deltaEntry) {
	b.WriteString("// ProfileMethodAllowed reports whether a method added in LSP 3.18 may be\n")
	b.WriteString("// used under profile. Methods that existed in 3.17 are always allowed.\n")
	b.WriteString("func ProfileMethodAllowed(profile protocol.Profile, caps *ClientCapabilities, method string) bool {\n")
	b.WriteString("\tswitch profile {\n")
	b.WriteString("\tcase protocol.Profile318:\n\t\treturn true\n")
	b.WriteString("\tcase protocol.Profile317:\n\t\tswitch method {\n")
	for _, entry := range methods {
		fmt.Fprintf(b, "\t\tcase %s:\n\t\t\treturn false\n", strconv.Quote(entry.Method))
	}
	b.WriteString("\t\tdefault:\n\t\t\treturn true\n\t\t}\n")
	b.WriteString("\tcase protocol.ProfileCompatible:\n\t\tswitch method {\n")
	for _, entry := range methods {
		gating := reviewedGating[entry.Key]
		fmt.Fprintf(b, "\t\tcase %s:\n", strconv.Quote(entry.Method))
		if gating.Ungated || gating.ClientCapability == "" {
			b.WriteString("\t\t\treturn false\n")
		} else {
			fmt.Fprintf(b, "\t\t\treturn capabilityPresent(caps, %s)\n", strconv.Quote(gating.ClientCapability))
		}
	}
	b.WriteString("\t\tdefault:\n\t\t\treturn true\n\t\t}\n")
	b.WriteString("\tdefault:\n\t\treturn false\n\t}\n}\n\n")
}

func findFieldDef(structDef *structDef, jsonName string) *field {
	for i := range structDef.fields {
		if structDef.fields[i].json == jsonName {
			return &structDef.fields[i]
		}
	}
	return nil
}

func hasOrDef(defs []*orDef, name string) bool {
	return findOrDef(defs, name) != nil
}

func findOrDef(defs []*orDef, name string) *orDef {
	for _, d := range defs {
		if d.name == name {
			return d
		}
	}
	return nil
}

func mapsKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	return keys
}
