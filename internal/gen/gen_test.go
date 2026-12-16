package gen

import (
	"bytes"
	"go/parser"
	"go/token"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/quick"

	"github.com/phillarmonic/parlando-lsp/internal/metamodel"
)

func pkgName(version string) string { return "lsp" + strings.ReplaceAll(version, ".", "") }

func TestGenerationIsDeterministicAndCurrent(t *testing.T) {
	for _, version := range metamodel.Versions() {
		m, err := metamodel.Load(version)
		if err != nil {
			t.Fatal(err)
		}
		first, err := Generate(m, pkgName(version), version)
		if err != nil {
			t.Fatalf("%s: %v", version, err)
		}
		second, err := Generate(m, pkgName(version), version)
		if err != nil {
			t.Fatal(err)
		}
		if !maps.EqualFunc(first, second, bytes.Equal) {
			t.Fatalf("%s: two generation runs differ", version)
		}
		dir := filepath.Join("..", "..", "protocol", pkgName(version))
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatalf("%s: %v", version, err)
		}
		onDisk := map[string][]byte{}
		for _, entry := range entries {
			if entry.IsDir() {
				continue
			}
			content, readErr := os.ReadFile(filepath.Join(dir, entry.Name()))
			if readErr != nil {
				t.Fatal(readErr)
			}
			onDisk[entry.Name()] = content
		}
		if !maps.EqualFunc(first, onDisk, bytes.Equal) {
			t.Errorf("%s generated tree is stale: run go run ./cmd/parlando-gen", version)
		}
	}
}

func TestSyntheticGolden(t *testing.T) {
	path := filepath.Join("testdata", "synthetic", "metaModel.json")
	source, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	m, err := metamodel.Parse(path, source)
	if err != nil {
		t.Fatal(err)
	}
	files, err := Generate(m, "sample", "9.9")
	if err != nil {
		t.Fatal(err)
	}
	goldenDir := filepath.Join("testdata", "synthetic", "golden")
	entries, err := os.ReadDir(goldenDir)
	if err != nil {
		t.Fatal(err)
	}
	expectedNames := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		expectedNames = append(expectedNames, entry.Name())
	}
	slices.Sort(expectedNames)
	gotNames := slices.Sorted(maps.Keys(files))
	if !slices.Equal(expectedNames, gotNames) {
		t.Fatalf("generated files = %v, golden files = %v", gotNames, expectedNames)
	}
	for _, name := range gotNames {
		want, readErr := os.ReadFile(filepath.Join(goldenDir, name))
		if readErr != nil {
			t.Fatal(readErr)
		}
		if !bytes.Equal(files[name], want) {
			t.Errorf("golden mismatch for %s", name)
		}
	}
	assertParseable(t, files)
}

func assertParseable(t *testing.T, files map[string][]byte) {
	t.Helper()
	fset := token.NewFileSet()
	for name, src := range files {
		if _, err := parser.ParseFile(fset, name, src, parser.AllErrors); err != nil {
			t.Errorf("generated %s does not parse: %v", name, err)
		}
	}
}

func TestNamingKeywordsAndAcronyms(t *testing.T) {
	keywords := []string{
		"break", "default", "func", "interface", "select", "case", "defer", "go",
		"map", "struct", "chan", "else", "goto", "package", "switch", "const",
		"fallthrough", "if", "range", "type", "continue", "for", "import",
		"return", "var", "_",
	}
	for _, keyword := range keywords {
		for _, got := range []string{exported(keyword), fieldName(keyword), methodIdent(keyword)} {
			if !token.IsIdentifier(got) {
				t.Errorf("%q produced invalid identifier %q", keyword, got)
			}
			if token.Lookup(got).IsKeyword() {
				t.Errorf("%q produced keyword %q", keyword, got)
			}
		}
	}
	cases := map[string]string{
		"documentUri": "DocumentURI",
		"id":          "ID",
		"url":         "URL",
		"clientId":    "ClientID",
		"rootUrl":     "RootURL",
	}
	for input, want := range cases {
		if got := fieldName(input); got != want {
			t.Errorf("fieldName(%q) = %q, want %q", input, got, want)
		}
	}
	if got := exported("_InitializeParams"); got != "InitializeParamsBase" {
		t.Errorf("exported(_InitializeParams) = %q", got)
	}
	if got := exported("LSPAny"); got != "LSPAny" {
		t.Errorf("exported(LSPAny) = %q", got)
	}
	if got := methodIdent("textDocument/semanticTokens/full/delta"); got != "TextDocumentSemanticTokensFullDelta" {
		t.Errorf("methodIdent = %q", got)
	}
}

func TestPropertyExportedNamesAreValid(t *testing.T) {
	property := func(input string) bool {
		name := exported(input)
		if !token.IsIdentifier(name) || token.Lookup(name).IsKeyword() {
			return false
		}
		field := fieldName(input)
		return token.IsIdentifier(field) && !token.Lookup(field).IsKeyword()
	}
	if err := quick.Check(property, &quick.Config{MaxCount: 200}); err != nil {
		t.Error(err)
	}
}

func TestPropertyAcronymCasing(t *testing.T) {
	cases := []struct {
		suffix string
		want   string
	}{
		{"Uri", "URI"},
		{"Id", "ID"},
		{"Url", "URL"},
	}
	for _, c := range cases {
		property := func(prefix string) bool {
			got := fieldName(prefix + c.suffix)
			return strings.HasSuffix(got, c.want) && token.IsIdentifier(got)
		}
		if err := quick.Check(property, &quick.Config{MaxCount: 100}); err != nil {
			t.Errorf("%s: %v", c.suffix, err)
		}
	}
}

func TestPropertyNamingCollisions(t *testing.T) {
	property := func(name string) bool {
		if name == "" {
			name = "x"
		}
		m := &metamodel.Model{
			MetaData: metamodel.MetaData{Version: "test"},
			Structures: []metamodel.Structure{{
				Name: "Collision",
				Properties: []metamodel.Property{
					{Name: name, Type: metamodel.Type{Kind: metamodel.KindBase, Name: metamodel.BaseString}},
					{Name: name + "-", Type: metamodel.Type{Kind: metamodel.KindBase, Name: metamodel.BaseString}},
				},
			}},
		}
		_, err := Generate(m, "sample", "test")
		return err != nil && strings.Contains(err.Error(), "two properties map to field")
	}
	if err := quick.Check(property, &quick.Config{MaxCount: 100}); err != nil {
		t.Error(err)
	}

	m := &metamodel.Model{
		MetaData: metamodel.MetaData{Version: "test"},
		Structures: []metamodel.Structure{
			{Name: "_Thing", Properties: []metamodel.Property{
				{Name: "value", Type: metamodel.Type{Kind: metamodel.KindBase, Name: metamodel.BaseString}},
			}},
			{Name: "ThingBase", Properties: []metamodel.Property{
				{Name: "value", Type: metamodel.Type{Kind: metamodel.KindBase, Name: metamodel.BaseString}},
			}},
		},
	}
	if _, err := Generate(m, "sample", "test"); err == nil || !strings.Contains(err.Error(), "generated twice") {
		t.Fatalf("top-level collision error = %v", err)
	}
}

func TestPropertyRecursiveOrTypes(t *testing.T) {
	property := func(seed string) bool {
		base := exported(seed)
		if base == "" {
			base = "X"
		}
		alias := base + "Tree"
		leaf := base + "Leaf"
		branch := base + "Branch"
		m := &metamodel.Model{
			MetaData: metamodel.MetaData{Version: "test"},
			Structures: []metamodel.Structure{
				{Name: leaf, Properties: []metamodel.Property{
					{Name: "value", Type: metamodel.Type{Kind: metamodel.KindBase, Name: metamodel.BaseString}},
				}},
				{Name: branch, Properties: []metamodel.Property{
					{Name: "value", Type: metamodel.Type{Kind: metamodel.KindReference, Name: alias}},
					{Name: "children", Optional: true, Type: metamodel.Type{
						Kind: metamodel.KindArray,
						Element: &metamodel.Type{
							Kind: metamodel.KindReference, Name: alias,
						},
					}},
				}},
			},
			TypeAliases: []metamodel.TypeAlias{{
				Name: alias,
				Type: metamodel.Type{Kind: metamodel.KindOr, Items: []metamodel.Type{
					{Kind: metamodel.KindReference, Name: leaf},
					{Kind: metamodel.KindReference, Name: branch},
				}},
			}},
		}
		files, err := Generate(m, "sample", "test")
		if err != nil {
			return false
		}
		fset := token.NewFileSet()
		for name, src := range files {
			if _, parseErr := parser.ParseFile(fset, name, src, parser.AllErrors); parseErr != nil {
				return false
			}
		}
		return bytes.Contains(files[FileOrTypes], []byte("type "+alias+" struct")) &&
			bytes.Contains(files[FileTests], []byte("TestOrTypeArmsRoundTrip"))
	}
	if err := quick.Check(property, &quick.Config{MaxCount: 50}); err != nil {
		t.Error(err)
	}
}

func TestPropertyAmbiguousOrTypeGeneration(t *testing.T) {
	property := func(seed string) bool {
		field := "name"
		left, right := "LeftShape", "RightShape"
		alias := exported(seed) + "Union"
		m := &metamodel.Model{
			MetaData: metamodel.MetaData{Version: "test"},
			Structures: []metamodel.Structure{
				{Name: left, Properties: []metamodel.Property{
					{Name: field, Type: metamodel.Type{Kind: metamodel.KindBase, Name: metamodel.BaseString}},
				}},
				{Name: right, Properties: []metamodel.Property{
					{Name: field, Type: metamodel.Type{Kind: metamodel.KindBase, Name: metamodel.BaseString}},
				}},
			},
			TypeAliases: []metamodel.TypeAlias{{
				Name: alias,
				Type: metamodel.Type{Kind: metamodel.KindOr, Items: []metamodel.Type{
					{Kind: metamodel.KindReference, Name: left},
					{Kind: metamodel.KindReference, Name: right},
				}},
			}},
		}
		files, err := Generate(m, "sample", "test")
		if err != nil {
			return false
		}
		fset := token.NewFileSet()
		for name, src := range files {
			if _, parseErr := parser.ParseFile(fset, name, src, parser.AllErrors); parseErr != nil {
				return false
			}
		}
		tests := files[FileTests]
		return bytes.Contains(tests, []byte("TestOrTypeErrors")) &&
			bytes.Contains(tests, []byte(alias+"/Ambiguous")) &&
			bytes.Contains(tests, []byte("variant.Members"))
	}
	if err := quick.Check(property, &quick.Config{MaxCount: 40}); err != nil {
		t.Error(err)
	}
}

func TestSyntheticGoKeywordsAndReservedNames(t *testing.T) {
	m := &metamodel.Model{
		MetaData: metamodel.MetaData{Version: "test"},
		Structures: []metamodel.Structure{{
			Name: "type",
			Properties: []metamodel.Property{
				{Name: "range", Type: metamodel.Type{Kind: metamodel.KindBase, Name: metamodel.BaseString}},
				{Name: "func", Type: metamodel.Type{Kind: metamodel.KindBase, Name: metamodel.BaseBoolean}},
				{Name: "map", Optional: true, Type: metamodel.Type{Kind: metamodel.KindBase, Name: metamodel.BaseInteger}},
			},
		}},
		Enumerations: []metamodel.Enumeration{{
			Name: "select",
			Type: metamodel.Type{Kind: metamodel.KindBase, Name: metamodel.BaseString},
			Values: []metamodel.EnumerationEntry{
				{Name: "default", Value: "default"},
				{Name: "case", Value: "case"},
			},
		}},
	}
	files, err := Generate(m, "sample", "test")
	if err != nil {
		t.Fatal(err)
	}
	assertParseable(t, files)
	for _, needle := range []string{"Type", "Range", "Func", "Map", "SelectDefault", "SelectCase"} {
		found := false
		for _, src := range files {
			if bytes.Contains(src, []byte(needle)) {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("generated files do not contain %s", needle)
		}
	}
}

func TestUnsupportedShapesFail(t *testing.T) {
	m, err := metamodel.Parse("test", []byte(`{"metaData":{"version":"x"},"requests":[],"notifications":[],"enumerations":[],"typeAliases":[],
	"structures":[{"name":"S","properties":[{"name":"t","type":{"kind":"tuple","items":[{"kind":"base","name":"string"},{"kind":"base","name":"integer"}]}}]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if _, genErr := Generate(m, "p", "x"); genErr == nil {
		t.Error("mixed tuple should not generate")
	}
	m, err = metamodel.Parse("test", []byte(`{"metaData":{"version":"x"},"requests":[],"notifications":[],"enumerations":[],"typeAliases":[],
	"structures":[{"name":"S","properties":[{"name":"r","type":{"kind":"reference","name":"Nope"}}]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if _, genErr := Generate(m, "p", "x"); genErr == nil {
		t.Error("dangling reference should not generate")
	}
}

func TestSyntheticModelUsesAllRequiredFeatures(t *testing.T) {
	path := filepath.Join("testdata", "synthetic", "metaModel.json")
	source, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	m, err := metamodel.Parse(path, source)
	if err != nil {
		t.Fatal(err)
	}
	files, err := Generate(m, "sample", "9.9")
	if err != nil {
		t.Fatal(err)
	}
	structures := string(files[FileStructures])
	for _, needle := range []string{
		"DocumentURI  string",
		"Range        string",
		"Flag         *bool",
		"NullableItem protocol.Nullable[ContainerNullableItem]",
		"Labels       []string",
		"Attributes   map[string]string",
		"Data         LSPAny",
	} {
		if !strings.Contains(structures, needle) {
			t.Errorf("synthetic structures missing %q", needle)
		}
	}
	orTypes := string(files[FileOrTypes])
	for _, needle := range []string{
		"type Choice struct",
		"NewChoiceFromString",
		"NewChoiceFromChoice2",
		"NewChoiceFromChoiceLiteral1",
		"type Choice2 struct",
		"type Overlap struct",
		"type RecTree struct",
		"type ContainerNullableItem struct",
	} {
		if !strings.Contains(orTypes, needle) {
			t.Errorf("synthetic or-types missing %q", needle)
		}
	}
	tests := string(files[FileTests])
	for _, needle := range []string{
		"TestOrTypeArmsRoundTrip",
		"Overlap/Left",
		"Overlap/Right",
		"Overlap/Ambiguous",
		"Overlap/WrongShape",
		"RecTree/RecLeaf",
		"RecTree/RecBranch",
		"ProgressToken/Int32",
	} {
		if !strings.Contains(tests, needle) {
			t.Errorf("synthetic tests missing %q", needle)
		}
	}
	aliases := string(files[FileAliases])
	for _, needle := range []string{
		"type LSPAny = protocol.RawValue",
		"type LSPObject = protocol.RawObject",
		"type LSPArray = protocol.RawArray",
	} {
		if !strings.Contains(aliases, needle) {
			t.Errorf("synthetic aliases missing %q", needle)
		}
	}
	methods := string(files[FileMethods])
	for _, needle := range []string{
		"SampleHover = protocol.NewRequest[Widget, protocol.Nullable[Container]](protocol.MethodMeta{",
		"\"sample/hover\"",
		"\"sampleHoverProvider\"",
		"\"sample.hover\"",
		"\"sample/registerCapability\"",
		"reflect.TypeFor[[]Widget]()",
		"reflect.TypeFor[Gadget]()",
		"reflect.TypeFor[Widget]()",
		"Shutdown = protocol.NewRequest[protocol.NoParams, protocol.Null](protocol.MethodMeta{",
		"RuntimeOwned: true",
		"SampleDidOpen = protocol.NewNotification[Widget](protocol.MethodMeta{",
		"Exit = protocol.NewNotification[protocol.NoParams](protocol.MethodMeta{",
	} {
		if !strings.Contains(methods, needle) {
			t.Errorf("synthetic methods missing %q", needle)
		}
	}
	tests += string(files[FileTests])
	for _, needle := range []string{
		"TestRequestDescriptors",
		"TestNotificationDescriptors",
		"SampleHover,",
		"reflect.TypeFor[protocol.Nullable[Container]]()",
	} {
		if !strings.Contains(tests, needle) {
			t.Errorf("synthetic method tests missing %q", needle)
		}
	}
}

func TestCapabilityTableCoversClientToServerMethods(t *testing.T) {
	if err := validateCapabilityTable(); err != nil {
		t.Fatal(err)
	}
	if len(reviewedCapabilities) != 14 {
		t.Fatalf("reviewed capability table has %d entries, want 14", len(reviewedCapabilities))
	}
	m, err := metamodel.Load(metamodel.V318)
	if err != nil {
		t.Fatal(err)
	}
	g, err := newGenerator(m)
	if err != nil {
		t.Fatal(err)
	}
	if err := g.resolveAll(); err != nil {
		t.Fatal(err)
	}
	defs := make(map[string]*methodDef, len(g.methodDefs))
	for _, d := range g.methodDefs {
		defs[d.method] = d
	}
	missing := map[string]bool{}
	fromModel := 0
	check := func(method string, direction metamodel.Direction, serverCapability string) {
		d := defs[method]
		if d == nil {
			t.Errorf("method %s has no descriptor", method)
			return
		}
		if d.direction != direction {
			t.Errorf("%s direction = %s, want %s", method, d.direction, direction)
		}
		if direction != metamodel.ClientToServer {
			return
		}
		if serverCapability != "" {
			fromModel++
			if d.serverCapability != serverCapability {
				t.Errorf("%s serverCapability = %q, want %q", method, d.serverCapability, serverCapability)
			}
			return
		}
		missing[method] = true
		if d.serverCapability == "" && !d.runtimeOwned && !d.dynamicRegistrationOnly {
			t.Errorf("client-to-server method %s has no server capability path or reviewed entry", method)
		}
	}
	for i := range m.Requests {
		r := &m.Requests[i]
		check(r.Method, r.MessageDirection, r.ServerCapability)
	}
	for i := range m.Notifications {
		n := &m.Notifications[i]
		check(n.Method, n.MessageDirection, n.ServerCapability)
	}
	if fromModel != 59 {
		t.Errorf("metaModel supplied serverCapability for %d client-to-server methods, want 59", fromModel)
	}
	if len(missing) != 14 {
		t.Errorf("metaModel omitted serverCapability for %d client-to-server methods, want 14", len(missing))
	}
	keys := slices.Sorted(maps.Keys(reviewedCapabilities))
	missingKeys := slices.Sorted(maps.Keys(missing))
	if !slices.Equal(keys, missingKeys) {
		t.Errorf("reviewed capability table entries = %v, want exactly %v", keys, missingKeys)
	}
	for method, entry := range reviewedCapabilities {
		d := defs[method]
		if d == nil {
			t.Errorf("reviewed capability table method %s has no descriptor", method)
			continue
		}
		if d.serverCapability != entry.ServerCapability || d.runtimeOwned != entry.RuntimeOwned || d.dynamicRegistrationOnly != entry.DynamicRegistrationOnly {
			t.Errorf("%s descriptor capability = (%q, %v, %v), want table entry (%q, %v, %v)", method,
				d.serverCapability, d.runtimeOwned, d.dynamicRegistrationOnly,
				entry.ServerCapability, entry.RuntimeOwned, entry.DynamicRegistrationOnly)
		}
	}
	if defs["typeHierarchy/supertypes"].serverCapability != "typeHierarchyProvider" ||
		defs["typeHierarchy/subtypes"].serverCapability != "typeHierarchyProvider" {
		t.Error("type hierarchy methods do not share typeHierarchyProvider")
	}
	if defs["notebookDocument/didOpen"].serverCapability != "notebookDocumentSync" ||
		defs["notebookDocument/didClose"].serverCapability != "notebookDocumentSync" {
		t.Error("notebook sync methods do not share notebookDocumentSync")
	}
	if !defs["initialize"].runtimeOwned || !defs["shutdown"].runtimeOwned ||
		!defs["initialized"].runtimeOwned || !defs["exit"].runtimeOwned ||
		!defs["$/setTrace"].runtimeOwned || !defs["window/workDoneProgress/cancel"].runtimeOwned {
		t.Error("lifecycle or runtime-owned methods are not marked runtime-owned")
	}
	if !defs["workspace/didChangeConfiguration"].dynamicRegistrationOnly ||
		!defs["workspace/didChangeWatchedFiles"].dynamicRegistrationOnly {
		t.Error("dynamic-registration-only methods are not marked")
	}
}

func TestCapabilityTableRejectsUncoveredAndStaleMethods(t *testing.T) {
	stringResult := &metamodel.Type{Kind: metamodel.KindBase, Name: metamodel.BaseString}
	uncovered := &metamodel.Model{
		MetaData: metamodel.MetaData{Version: "test"},
		Requests: []metamodel.Request{
			{Method: "sample/covered", MessageDirection: metamodel.ClientToServer, ServerCapability: "coveredProvider", Result: stringResult},
			{Method: "sample/uncovered", MessageDirection: metamodel.ClientToServer, Result: stringResult},
		},
	}
	if _, err := Generate(uncovered, "sample", "test"); err == nil ||
		!strings.Contains(err.Error(), "sample/uncovered") || !strings.Contains(err.Error(), "capability table") {
		t.Fatalf("uncovered client-to-server method error = %v, want capability table failure naming sample/uncovered", err)
	}
	stale := &metamodel.Model{
		MetaData: metamodel.MetaData{Version: "test"},
		Requests: []metamodel.Request{{
			Method:           "shutdown",
			MessageDirection: metamodel.ClientToServer,
			ServerCapability: "shutdownProvider",
			Result:           &metamodel.Type{Kind: metamodel.KindBase, Name: metamodel.BaseNull},
		}},
	}
	if _, err := Generate(stale, "sample", "test"); err == nil ||
		!strings.Contains(err.Error(), "stale") || !strings.Contains(err.Error(), "shutdown") {
		t.Fatalf("stale table entry error = %v, want stale capability table failure naming shutdown", err)
	}
}

func TestMethodDescriptorsMatchMetaModel(t *testing.T) {
	for _, version := range metamodel.Versions() {
		m, err := metamodel.Load(version)
		if err != nil {
			t.Fatal(err)
		}
		g, err := newGenerator(m)
		if err != nil {
			t.Fatal(err)
		}
		if resolveErr := g.resolveAll(); resolveErr != nil {
			t.Fatal(resolveErr)
		}
		if len(g.methodDefs) != len(m.Requests)+len(m.Notifications) {
			t.Fatalf("%s: %d descriptors for %d requests and %d notifications", version, len(g.methodDefs), len(m.Requests), len(m.Notifications))
		}
		byMethod := make(map[string]*methodDef, len(g.methodDefs))
		for _, d := range g.methodDefs {
			if _, duplicate := byMethod[d.method]; duplicate {
				t.Errorf("%s: duplicate descriptor for %s", version, d.method)
			}
			byMethod[d.method] = d
			if d.ident == "" || d.ident != g.methodVars[d.method] {
				t.Errorf("%s: %s descriptor identifier = %q", version, d.method, d.ident)
			}
		}
		for i := range m.Requests {
			r := &m.Requests[i]
			d := byMethod[r.Method]
			if d == nil || d.notification {
				t.Errorf("%s: request %s has no request descriptor", version, r.Method)
				continue
			}
			if d.direction != r.MessageDirection {
				t.Errorf("%s: %s direction = %s, want %s", version, r.Method, d.direction, r.MessageDirection)
			}
			if r.Params == nil {
				if d.params.expr != "protocol.NoParams" {
					t.Errorf("%s: %s params = %s, want protocol.NoParams", version, r.Method, d.params.expr)
				}
			} else if d.params.expr == "" {
				t.Errorf("%s: %s has empty params type", version, r.Method)
			}
			if d.result.expr == "" {
				t.Errorf("%s: %s has empty result type", version, r.Method)
			}
			if r.Result != nil && r.Result.IsNull() && d.result.expr != "protocol.Null" {
				t.Errorf("%s: %s null result = %s, want protocol.Null", version, r.Method, d.result.expr)
			}
			if d.clientCapability != r.ClientCapability || d.registrationMethod != r.RegistrationMethod {
				t.Errorf("%s: %s metadata = (%q, %q), want (%q, %q)", version, r.Method,
					d.clientCapability, d.registrationMethod, r.ClientCapability, r.RegistrationMethod)
			}
		}
		for i := range m.Notifications {
			n := &m.Notifications[i]
			d := byMethod[n.Method]
			if d == nil || !d.notification {
				t.Errorf("%s: notification %s has no notification descriptor", version, n.Method)
				continue
			}
			if d.direction != n.MessageDirection {
				t.Errorf("%s: %s direction = %s, want %s", version, n.Method, d.direction, n.MessageDirection)
			}
			if n.Params == nil {
				if d.params.expr != "protocol.NoParams" {
					t.Errorf("%s: %s params = %s, want protocol.NoParams", version, n.Method, d.params.expr)
				}
			} else if d.params.expr == "" {
				t.Errorf("%s: %s has empty params type", version, n.Method)
			}
			if d.clientCapability != n.ClientCapability || d.registrationMethod != n.RegistrationMethod {
				t.Errorf("%s: %s metadata = (%q, %q), want (%q, %q)", version, n.Method,
					d.clientCapability, d.registrationMethod, n.ClientCapability, n.RegistrationMethod)
			}
		}
		if version == metamodel.V317 {
			for _, d := range g.methodDefs {
				if d.serverCapability != "" || d.runtimeOwned || d.dynamicRegistrationOnly {
					t.Errorf("%s: %s carries capability metadata absent from the 3.17 metaModel", version, d.method)
				}
			}
		}
		files, err := Generate(m, pkgName(version), version)
		if err != nil {
			t.Fatal(err)
		}
		methods := string(files[FileMethods])
		if got := strings.Count(methods, "protocol.NewRequest["); got != len(m.Requests) {
			t.Errorf("%s: methods source has %d request descriptors, want %d", version, got, len(m.Requests))
		}
		if got := strings.Count(methods, "protocol.NewNotification["); got != len(m.Notifications) {
			t.Errorf("%s: methods source has %d notification descriptors, want %d", version, got, len(m.Notifications))
		}
		for _, d := range g.methodDefs {
			ctor := "protocol.NewNotification[" + d.params.expr + "]"
			if !d.notification {
				ctor = "protocol.NewRequest[" + d.params.expr + ", " + d.result.expr + "]"
			}
			needle := d.ident + " = " + ctor + "(protocol.MethodMeta{"
			if !strings.Contains(methods, needle) {
				t.Errorf("%s: methods source missing %s", version, needle)
			}
			if !strings.Contains(methods, strconv.Quote(d.method)) {
				t.Errorf("%s: methods source missing method %s", version, d.method)
			}
		}
		if version == metamodel.V318 {
			for _, needle := range []string{
				"TextDocumentHover = protocol.NewRequest[HoverParams, protocol.Nullable[Hover]](protocol.MethodMeta{",
				"Shutdown = protocol.NewRequest[protocol.NoParams, protocol.Null](protocol.MethodMeta{",
				"Exit = protocol.NewNotification[protocol.NoParams](protocol.MethodMeta{",
				"WorkspaceSymbolMethod = protocol.NewRequest[WorkspaceSymbolParams, ",
				"\"typeHierarchyProvider\"",
				"\"notebookDocumentSync\"",
				"RuntimeOwned: true",
				"DynamicRegistrationOnly: true",
			} {
				if !strings.Contains(methods, needle) {
					t.Errorf("%s: methods source missing %q", version, needle)
				}
			}
		}
	}
}
