package gen

import (
	"maps"
	"strings"
	"testing"

	"github.com/phillarmonic/parlando-lsp/internal/metamodel"
)

func testBaseString() metamodel.Type {
	return metamodel.Type{Kind: metamodel.KindBase, Name: metamodel.BaseString}
}

func testModel(structures ...metamodel.Structure) *metamodel.Model {
	return &metamodel.Model{
		MetaData:   metamodel.MetaData{Version: "test"},
		Structures: structures,
	}
}

func TestDeltaTableCoversStructuralAdditions(t *testing.T) {
	oldModel, err := metamodel.Load(metamodel.V317)
	if err != nil {
		t.Fatal(err)
	}
	newModel, err := metamodel.Load(metamodel.V318)
	if err != nil {
		t.Fatal(err)
	}
	entries, err := deriveDelta(oldModel, newModel)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 37 {
		t.Fatalf("delta entries = %d, want 37", len(entries))
	}
	byKey := make(map[string]deltaEntry, len(entries))
	for _, e := range entries {
		if _, duplicate := byKey[e.Key]; duplicate {
			t.Errorf("duplicate delta key %s", e.Key)
		}
		byKey[e.Key] = e
		if e.Kind != deltaMethodAdded && e.OldType == "" {
			t.Errorf("%s has no matching lsp317 type", e.Key)
		}
	}
	want := map[string]deltaKind{
		"property:ApplyWorkspaceEditParams.metadata":                          deltaPropertyAdded,
		"property:ClientSignatureInformationOptions.noActiveParameterSupport": deltaPropertyAdded,
		"property:Command.tooltip":                                            deltaPropertyAdded,
		"property:CompletionListCapabilities.applyKindSupport":                deltaPropertyAdded,
		"property:WorkspaceOptions.textDocumentContent":                       deltaPropertyAdded,
		"union-arm:Diagnostic.message.MarkupContent":                          deltaUnionArmAdded,
		"union-arm:DocumentDiagnosticReportProgress.DocumentDiagnosticReport": deltaUnionArmAdded,
		"union-arm:SignatureHelp.activeParameter.null":                        deltaUnionArmAdded,
		"union-arm:SignatureInformation.activeParameter.null":                 deltaUnionArmAdded,
		"union-arm:TextDocumentEdit.edits.SnippetTextEdit":                    deltaUnionArmAdded,
		"union-arm:TextDocumentFilterLanguage.pattern.RelativePattern":        deltaUnionArmAdded,
		"union-arm:NotebookDocumentFilterPattern.pattern.RelativePattern":     deltaUnionArmAdded,
		"method:workspace/textDocumentContent":                                deltaMethodAdded,
		"method:workspace/textDocumentContent/refresh":                        deltaMethodAdded,
	}
	for key, kind := range want {
		entry, ok := byKey[key]
		if !ok {
			t.Errorf("delta table missing %s", key)
			continue
		}
		if entry.Kind != kind {
			t.Errorf("%s kind = %s, want %s", key, entry.Kind, kind)
		}
	}
	for _, pureExtraction := range []string{
		"property:InitializeResult.serverInfo",
		"property:CodeAction.disabled",
		"property:WorkspaceSymbol.location",
		"property:TextDocumentFilter.pattern",
	} {
		if _, ok := byKey[pureExtraction]; ok {
			t.Errorf("pure literal-to-structure extraction was reported as delta entry %s", pureExtraction)
		}
	}
}

func TestGatingTableCoversEveryDeltaEntry(t *testing.T) {
	oldModel, err := metamodel.Load(metamodel.V317)
	if err != nil {
		t.Fatal(err)
	}
	newModel, err := metamodel.Load(metamodel.V318)
	if err != nil {
		t.Fatal(err)
	}
	entries, err := deriveDelta(oldModel, newModel)
	if err != nil {
		t.Fatal(err)
	}
	g, err := newGenerator(newModel)
	if err != nil {
		t.Fatal(err)
	}
	if err := g.resolveAll(); err != nil {
		t.Fatal(err)
	}
	if err := validateGatingTable(entries, g.methodDefs, g); err != nil {
		t.Fatal(err)
	}
	if len(reviewedGating) != len(entries) {
		t.Fatalf("reviewed gating entries = %d, delta entries = %d", len(reviewedGating), len(entries))
	}
	if entry := reviewedGating["property:Command.tooltip"]; !entry.Ungated || entry.ClientCapability != "" {
		t.Errorf("Command.tooltip gating = %+v, want ungated", entry)
	}
	if entry := reviewedGating["union-arm:DocumentDiagnosticReportProgress.DocumentDiagnosticReport"]; !entry.Ungated {
		t.Errorf("DocumentDiagnosticReportProgress arm gating = %+v, want ungated", entry)
	}
	defs := make(map[string]*methodDef, len(g.methodDefs))
	for _, d := range g.methodDefs {
		defs[d.method] = d
	}
	for _, e := range entries {
		if e.Kind != deltaMethodAdded {
			continue
		}
		gate := reviewedGating[e.Key]
		def := defs[e.Method]
		if def == nil {
			t.Fatalf("delta method %s has no descriptor", e.Method)
		}
		if def.clientCapability != "" && gate.ClientCapability != def.clientCapability {
			t.Errorf("%s gating capability %q, descriptor %q", e.Method, gate.ClientCapability, def.clientCapability)
		}
	}
	if defs["workspace/textDocumentContent"].clientCapability != "workspace.textDocumentContent" {
		t.Error("workspace/textDocumentContent descriptor is missing its clientCapability")
	}
	if defs["workspace/textDocumentContent/refresh"].clientCapability != "" {
		t.Error("workspace/textDocumentContent/refresh unexpectedly gained a metaModel clientCapability; update the reviewed gating table")
	}
}

func TestGatingTableRejectsMissingStaleAndMismatchedEntries(t *testing.T) {
	oldModel, err := metamodel.Load(metamodel.V317)
	if err != nil {
		t.Fatal(err)
	}
	newModel, err := metamodel.Load(metamodel.V318)
	if err != nil {
		t.Fatal(err)
	}
	entries, err := deriveDelta(oldModel, newModel)
	if err != nil {
		t.Fatal(err)
	}
	g, err := newGenerator(newModel)
	if err != nil {
		t.Fatal(err)
	}
	if err := g.resolveAll(); err != nil {
		t.Fatal(err)
	}
	copyTable := func() map[string]gatingEntry {
		out := make(map[string]gatingEntry, len(reviewedGating))
		maps.Copy(out, reviewedGating)
		return out
	}

	missing := copyTable()
	delete(missing, "property:Command.tooltip")
	if err := validateGatingTableWith(entries, g.methodDefs, g, missing); err == nil ||
		!strings.Contains(err.Error(), "property:Command.tooltip") || !strings.Contains(err.Error(), "no reviewed gating decision") {
		t.Fatalf("missing gating error = %v", err)
	}
	stale := copyTable()
	stale["property:NoSuchType.field"] = gatingEntry{Ungated: true, Rationale: "stale test entry"}
	if err := validateGatingTableWith(entries, g.methodDefs, g, stale); err == nil || !strings.Contains(err.Error(), "stale") {
		t.Fatalf("stale gating error = %v", err)
	}
	mismatch := copyTable()
	mismatch["method:workspace/textDocumentContent"] = gatingEntry{
		ClientCapability: "textDocument.hover",
		Rationale:        "deliberately wrong descriptor path",
	}
	if err := validateGatingTableWith(entries, g.methodDefs, g, mismatch); err == nil ||
		!strings.Contains(err.Error(), "does not match descriptor clientCapability") {
		t.Fatalf("mismatched method gating error = %v", err)
	}
	badDecision := copyTable()
	badDecision["property:Command.tooltip"] = gatingEntry{ClientCapability: "textDocument.hover", Ungated: true, Rationale: "both"}
	if err := validateGatingTableWith(entries, g.methodDefs, g, badDecision); err == nil ||
		!strings.Contains(err.Error(), "not both") {
		t.Fatalf("invalid gating decision error = %v", err)
	}
	if _, err := resolveCapabilityPath(g, "textDocument.noSuchCapability"); err == nil {
		t.Fatal("resolveCapabilityPath accepted an unknown capability")
	}
}

func TestGenerateFailsOnDeltaEntryWithoutGatingDecision(t *testing.T) {
	oldModel := testModel(metamodel.Structure{
		Name: "Sample",
		Properties: []metamodel.Property{{
			Name: "a", Type: testBaseString(),
		}},
	})
	newModel := testModel(metamodel.Structure{
		Name: "Sample",
		Properties: []metamodel.Property{
			{Name: "a", Type: testBaseString()},
			{Name: "b", Optional: true, Type: testBaseString()},
		},
	})
	_, err := generateWithBaseline(newModel, oldModel, "sample", "3.18")
	if err == nil || !strings.Contains(err.Error(), "property:Sample.b") || !strings.Contains(err.Error(), "no reviewed gating decision") {
		t.Fatalf("missing gating generation error = %v", err)
	}
}

func TestDeltaDerivationHandlesSyntheticShapes(t *testing.T) {
	innerOld := metamodel.Type{Kind: metamodel.KindLiteral, Literal: &metamodel.StructureLiteral{Properties: []metamodel.Property{{
		Name: "a", Type: testBaseString(),
	}}}}
	outerOld := metamodel.Structure{Name: "Outer", Properties: []metamodel.Property{{
		Name: "inner", Type: innerOld,
	}}}
	innerNew := metamodel.Structure{Name: "Inner", Properties: []metamodel.Property{
		{Name: "a", Type: testBaseString()},
		{Name: "b", Optional: true, Type: testBaseString()},
	}}
	outerNew := metamodel.Structure{Name: "Outer", Properties: []metamodel.Property{{
		Name: "inner", Type: metamodel.Type{Kind: metamodel.KindReference, Name: "Inner"},
	}}}
	entries, err := deriveDelta(testModel(outerOld), testModel(outerNew, innerNew))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Key != "property:Inner.b" || entries[0].OldType == "" {
		t.Fatalf("nested replaced-literal delta = %+v, want property:Inner.b with old target", entries)
	}

	baseOuter := metamodel.Structure{Name: "Outer", Properties: []metamodel.Property{{
		Name: "value", Type: testBaseString(),
	}}}
	extra := metamodel.Structure{Name: "Extra", Properties: []metamodel.Property{{
		Name: "a", Type: testBaseString(),
	}}}
	widenedOuter := metamodel.Structure{Name: "Outer", Properties: []metamodel.Property{{
		Name: "value", Type: metamodel.Type{Kind: metamodel.KindOr, Items: []metamodel.Type{
			testBaseString(),
			{Kind: metamodel.KindReference, Name: "Extra"},
		}},
	}}}
	entries, err = deriveDelta(testModel(baseOuter, extra), testModel(widenedOuter, extra))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Key != "union-arm:Outer.value.Extra" || entries[0].Arm != "Extra" {
		t.Fatalf("widened union delta = %+v, want union-arm:Outer.value.Extra", entries)
	}

	// A pure literal-to-structure extraction produces no entries.
	sameInner := metamodel.Structure{Name: "Inner", Properties: []metamodel.Property{{
		Name: "a", Type: testBaseString(),
	}}}
	entries, err = deriveDelta(testModel(outerOld), testModel(outerNew, sameInner))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("pure extraction delta = %+v, want none", entries)
	}

	// A new method row appears as a method-added entry.
	newMethodModel := testModel(outerNew, sameInner)
	newMethodModel.Requests = []metamodel.Request{{
		Method:           "sample/new",
		MessageDirection: metamodel.ClientToServer,
		Result:           &metamodel.Type{Kind: metamodel.KindBase, Name: metamodel.BaseString},
	}}
	entries, err = deriveDelta(testModel(outerOld), newMethodModel)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Key != "method:sample/new" || entries[0].Kind != deltaMethodAdded {
		t.Fatalf("new method delta = %+v", entries)
	}
}

func TestDeltaDerivationRejectsNarrowingAndRequiredAdditions(t *testing.T) {
	t.Run("new required property", func(t *testing.T) {
		oldModel := testModel(metamodel.Structure{Name: "S", Properties: []metamodel.Property{{Name: "a", Type: testBaseString()}}})
		newModel := testModel(metamodel.Structure{Name: "S", Properties: []metamodel.Property{
			{Name: "a", Type: testBaseString()},
			{Name: "b", Type: testBaseString()},
		}})
		if _, err := deriveDelta(oldModel, newModel); err == nil || !strings.Contains(err.Error(), "new required property") {
			t.Fatalf("new required property error = %v", err)
		}
	})
	t.Run("optionality change", func(t *testing.T) {
		oldModel := testModel(metamodel.Structure{Name: "S", Properties: []metamodel.Property{{Name: "a", Optional: true, Type: testBaseString()}}})
		newModel := testModel(metamodel.Structure{Name: "S", Properties: []metamodel.Property{{Name: "a", Type: testBaseString()}}})
		if _, err := deriveDelta(oldModel, newModel); err == nil || !strings.Contains(err.Error(), "changed optionality") {
			t.Fatalf("optionality change error = %v", err)
		}
	})
	t.Run("removed union arm", func(t *testing.T) {
		oldModel := testModel(metamodel.Structure{Name: "S", Properties: []metamodel.Property{{
			Name: "x", Type: metamodel.Type{Kind: metamodel.KindOr, Items: []metamodel.Type{testBaseString(), {Kind: metamodel.KindBase, Name: metamodel.BaseInteger}}},
		}}})
		newModel := testModel(metamodel.Structure{Name: "S", Properties: []metamodel.Property{{
			Name: "x", Type: testBaseString(),
		}}})
		if _, err := deriveDelta(oldModel, newModel); err == nil || !strings.Contains(err.Error(), "removed or narrowed") {
			t.Fatalf("removed union arm error = %v", err)
		}
	})
}

func TestProfileGenerationEmitsProfileMarshalersAndTests(t *testing.T) {
	model, err := metamodel.Load(metamodel.V318)
	if err != nil {
		t.Fatal(err)
	}
	files, err := Generate(model, "lsp318", metamodel.V318)
	if err != nil {
		t.Fatal(err)
	}
	profile, ok := files[FileProfile]
	if !ok {
		t.Fatal("generated lsp318 has no profile_gen.go")
	}
	profileText := string(profile)
	for _, needle := range []string{
		"func ProfileMarshalers(profile protocol.Profile, caps *ClientCapabilities) *json.Marshalers",
		"func ProfileMethodAllowed(profile protocol.Profile, caps *ClientCapabilities, method string) bool",
		"func (p profileEncoder) marshalDiagnostic",
		"w.Message = DiagnosticMessage{Value: markup.Value}",
		"w.ActiveParameter = protocol.Nullable[uint32]{}",
		"SnippetTextEdit",
		"RelativePattern",
		"workspace.workspaceEdit.snippetEditSupport",
		"textDocument.diagnostic.markupMessageSupport",
		"func capabilityPresent(caps *ClientCapabilities, path string) bool",
	} {
		if !strings.Contains(profileText, needle) {
			t.Errorf("profile_gen.go missing %q", needle)
		}
	}
	tests := string(files[FileTests])
	for _, needle := range []string{
		"TestProfile317DeltaOracle",
		"TestProfile317MethodSamplesOracle",
		"TestProfileMethodGating",
		"errors.AsType[*protocol.ProfileError]",
		"decodeStrictProfile[lsp317.Diagnostic]",
		"ProfileCompatible without capability",
	} {
		if !strings.Contains(tests, needle) {
			t.Errorf("generated profile tests missing %q", needle)
		}
	}
	assertParseable(t, files)

	oldModel, err := metamodel.Load(metamodel.V317)
	if err != nil {
		t.Fatal(err)
	}
	oldFiles, err := Generate(oldModel, "lsp317", metamodel.V317)
	if err != nil {
		t.Fatal(err)
	}
	if _, exists := oldFiles[FileProfile]; exists {
		t.Fatal("lsp317 must not emit profile_gen.go")
	}
}
