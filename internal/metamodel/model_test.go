package metamodel

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestLoadEveryVersion(t *testing.T) {
	want := map[string]struct {
		structures, enumerations, aliases, requests, notifications, orTypes int
	}{
		V317: {structures: 324, enumerations: 37, aliases: 21, requests: 67, notifications: 26, orTypes: 132},
		V318: {structures: 387, enumerations: 40, aliases: 23, requests: 69, notifications: 26, orTypes: 137},
	}
	for _, version := range Versions() {
		model, err := Load(version)
		if err != nil {
			t.Fatalf("Load(%q): %v", version, err)
		}
		if model.MetaData.Version != version+".0" {
			t.Errorf("%s: metaData.version = %q, want %q", version, model.MetaData.Version, version+".0")
		}
		got := struct {
			structures, enumerations, aliases, requests, notifications, orTypes int
		}{
			structures:    len(model.Structures),
			enumerations:  len(model.Enumerations),
			aliases:       len(model.TypeAliases),
			requests:      len(model.Requests),
			notifications: len(model.Notifications),
			orTypes:       countOrTypes(model),
		}
		if got != want[version] {
			t.Errorf("%s: counts = %+v, want %+v", version, got, want[version])
		}
	}
}

func TestEmbeddedFilesMatchPinnedHashes(t *testing.T) {
	pinned := map[string]string{
		V317: "c207890d9e0f54d8f9e462a924670f563423ec9af90a0a369645ff55384c8d6d",
		V318: "ce9e95e3c2a1ef333f5b7d64be7c8d31138af736a3d128cd5d99165e9dd26a5d",
	}
	for _, version := range Versions() {
		data, err := Bytes(version)
		if err != nil {
			t.Fatalf("Bytes(%q): %v", version, err)
		}
		sum := sha256.Sum256(data)
		if got := hex.EncodeToString(sum[:]); got != pinned[version] {
			t.Errorf("%s: sha256 = %s, want %s", version, got, pinned[version])
		}
	}
}

func TestRepresentativeDeclarations(t *testing.T) {
	model317, err := Load(V317)
	if err != nil {
		t.Fatal(err)
	}
	model318, err := Load(V318)
	if err != nil {
		t.Fatal(err)
	}

	init317 := structureNamed(t, model317, "InitializeResult")
	serverInfo317 := propertyNamed(t, init317, "serverInfo")
	if serverInfo317.Type.Kind != KindLiteral || serverInfo317.Type.Literal == nil {
		t.Fatalf("3.17 InitializeResult.serverInfo = %+v, want structure literal", serverInfo317.Type)
	}
	if got := len(serverInfo317.Type.Literal.Properties); got != 2 {
		t.Errorf("3.17 serverInfo literal properties = %d, want 2", got)
	}
	nameProp := propertyNamed(t, &Structure{Properties: serverInfo317.Type.Literal.Properties}, "name")
	if nameProp.Type.Kind != KindBase || nameProp.Type.Name != BaseString {
		t.Errorf("3.17 serverInfo.name type = %+v, want base string", nameProp.Type)
	}
	versionProp := propertyNamed(t, &Structure{Properties: serverInfo317.Type.Literal.Properties}, "version")
	if !versionProp.Optional {
		t.Error("3.17 serverInfo.version is not optional")
	}

	init318 := structureNamed(t, model318, "InitializeResult")
	serverInfo318 := propertyNamed(t, init318, "serverInfo")
	if serverInfo318.Type.Kind != KindReference || serverInfo318.Type.Name != "ServerInfo" {
		t.Errorf("3.18 InitializeResult.serverInfo = %+v, want reference ServerInfo", serverInfo318.Type)
	}

	impl := structureNamed(t, model318, "ImplementationParams")
	if len(impl.Extends) != 1 || impl.Extends[0].Kind != KindReference || impl.Extends[0].Name != "TextDocumentPositionParams" {
		t.Errorf("3.18 ImplementationParams extends = %+v", impl.Extends)
	}
	if len(impl.Mixins) != 2 ||
		impl.Mixins[0].Name != "WorkDoneProgressParams" ||
		impl.Mixins[1].Name != "PartialResultParams" {
		t.Errorf("3.18 ImplementationParams mixins = %+v", impl.Mixins)
	}

	severity := enumerationNamed(t, model317, "DiagnosticSeverity")
	if severity.Type.Kind != KindBase || severity.Type.Name != BaseUinteger {
		t.Errorf("DiagnosticSeverity type = %+v, want base uinteger", severity.Type)
	}
	if len(severity.Values) != 4 || severity.Values[0].Name != "Error" || severity.Values[0].Value == nil {
		t.Errorf("DiagnosticSeverity values = %+v", severity.Values)
	}

	lspAny := aliasNamed(t, model318, "LSPAny")
	if lspAny.Type.Kind != KindOr || len(lspAny.Type.Items) != 8 {
		t.Fatalf("3.18 LSPAny type = %+v, want or with 8 items", lspAny.Type)
	}
	last := lspAny.Type.Items[len(lspAny.Type.Items)-1]
	if !last.IsNull() {
		t.Errorf("3.18 LSPAny last item = %+v, want null", last)
	}

	hover := requestNamed(t, model317, "textDocument/hover")
	if hover.Method != "textDocument/hover" || hover.MessageDirection != ClientToServer {
		t.Errorf("hover request = %+v", hover)
	}
	if hover.Params == nil || hover.Params.Kind != KindReference || hover.Params.Name != "HoverParams" {
		t.Errorf("hover params = %+v, want reference HoverParams", hover.Params)
	}
	if hover.Result == nil || hover.Result.Kind != KindOr || len(hover.Result.Items) != 2 ||
		hover.Result.Items[0].Name != "Hover" || !hover.Result.Items[1].IsNull() {
		t.Errorf("hover result = %+v, want Hover | null", hover.Result)
	}

	didOpen := notificationNamed(t, model317, "textDocument/didOpen")
	if didOpen.Params == nil || didOpen.Params.Kind != KindReference || didOpen.Params.Name != "DidOpenTextDocumentParams" {
		t.Errorf("didOpen params = %+v, want reference DidOpenTextDocumentParams", didOpen.Params)
	}
}

func TestPolymorphicTypeValues(t *testing.T) {
	model, err := Parse("synthetic.json", []byte(`{"metaData":{"version":"synthetic"},`+
		`"requests":[],"notifications":[],"enumerations":[],"typeAliases":[],`+
		`"structures":[{"name":"S","properties":[`+
		`{"name":"m","type":{"kind":"map","key":{"kind":"base","name":"string"},"value":{"kind":"base","name":"integer"}}},`+
		`{"name":"l","type":{"kind":"literal","value":{"properties":[{"name":"a","type":{"kind":"base","name":"string"}}]}}},`+
		`{"name":"s","type":{"kind":"stringLiteral","value":"create"}},`+
		`{"name":"i","type":{"kind":"integerLiteral","value":7}},`+
		`{"name":"b","type":{"kind":"booleanLiteral","value":true}}`+
		`]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	properties := model.Structures[0].Properties
	if properties[0].Type.MapValue == nil || properties[0].Type.MapValue.Name != BaseInteger {
		t.Errorf("map value = %+v", properties[0].Type)
	}
	if properties[1].Type.Literal == nil || properties[1].Type.Literal.Properties[0].Name != "a" {
		t.Errorf("literal = %+v", properties[1].Type)
	}
	if properties[2].Type.Value != "create" {
		t.Errorf("string literal = %#v", properties[2].Type.Value)
	}
	if properties[3].Type.Value != int64(7) {
		t.Errorf("integer literal = %#v", properties[3].Type.Value)
	}
	if properties[4].Type.Value != true {
		t.Errorf("boolean literal = %#v", properties[4].Type.Value)
	}
}

func TestMalformedMetaModelErrors(t *testing.T) {
	valid := `{"metaData":{"version":"test"},"requests":[],"notifications":[],"structures":[],"enumerations":[],"typeAliases":[]}`
	tests := []struct {
		name      string
		document  string
		wantField string
	}{
		{
			name:      "wrong version kind",
			document:  strings.Replace(valid, `"version":"test"`, `"version":5`, 1),
			wantField: "/metaData/version",
		},
		{
			name:      "missing top-level section",
			document:  `{"metaData":{"version":"test"},"requests":[],"structures":[],"enumerations":[],"typeAliases":[]}`,
			wantField: "/notifications",
		},
		{
			name:      "missing structure name",
			document:  `{"metaData":{"version":"test"},"requests":[],"notifications":[],"structures":[{"properties":[]}],"enumerations":[],"typeAliases":[]}`,
			wantField: "/structures/0/name",
		},
		{
			name:      "unknown type kind",
			document:  `{"metaData":{"version":"test"},"requests":[],"notifications":[],"structures":[{"name":"S","properties":[{"name":"x","type":{"kind":"wat"}}]}],"enumerations":[],"typeAliases":[]}`,
			wantField: "/structures/0/properties/0/type",
		},
		{
			name:      "missing map value",
			document:  `{"metaData":{"version":"test"},"requests":[],"notifications":[],"structures":[{"name":"S","properties":[{"name":"x","type":{"kind":"map","key":{"kind":"base","name":"string"}}}]}],"enumerations":[],"typeAliases":[]}`,
			wantField: "/structures/0/properties/0/type",
		},
		{
			name:      "unknown member",
			document:  `{"metaData":{"version":"test","extra":true},"requests":[],"notifications":[],"structures":[],"enumerations":[],"typeAliases":[]}`,
			wantField: "/metaData/extra",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Parse("bad.json", []byte(tt.document))
			typed := requireError(t, err)
			if typed.File != "bad.json" {
				t.Errorf("File = %q, want bad.json", typed.File)
			}
			if typed.Field != tt.wantField {
				t.Errorf("Field = %q, want %q (%v)", typed.Field, tt.wantField, err)
			}
			if !strings.Contains(err.Error(), "bad.json") || !strings.Contains(err.Error(), typed.Field) {
				t.Errorf("Error() = %q, want file and field", err.Error())
			}
		})
	}

	t.Run("truncated JSON", func(t *testing.T) {
		_, err := Parse("truncated.json", []byte(`{"metaData":`))
		typed := requireError(t, err)
		if typed.File != "truncated.json" || typed.Field == "" {
			t.Errorf("error = %+v, want file and field", typed)
		}
	})
}

func TestMissingFileError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "missing.json")
	_, err := LoadFile(path)
	typed := requireError(t, err)
	if typed.File != path {
		t.Errorf("File = %q, want %q", typed.File, path)
	}
	if typed.Field != "$" {
		t.Errorf("Field = %q, want $", typed.Field)
	}
	if !errors.Is(err, os.ErrNotExist) {
		t.Errorf("error %v does not wrap os.ErrNotExist", err)
	}
}

func TestUnsupportedVersionError(t *testing.T) {
	_, err := Load("3.19")
	typed := requireError(t, err)
	if typed.File != "3.19/metaModel.json" || typed.Field != "/metaData/version" {
		t.Errorf("error = %+v", typed)
	}
}

func requireError(t *testing.T, err error) *Error {
	t.Helper()
	if err == nil {
		t.Fatal("expected an error")
	}
	typed, ok := errors.AsType[*Error](err)
	if !ok {
		t.Fatalf("error type = %T, want *Error: %v", err, err)
	}
	return typed
}

func structureNamed(t *testing.T, model *Model, name string) *Structure {
	t.Helper()
	index := slices.IndexFunc(model.Structures, func(s Structure) bool { return s.Name == name })
	if index < 0 {
		t.Fatalf("structure %q not found", name)
	}
	return &model.Structures[index]
}

func enumerationNamed(t *testing.T, model *Model, name string) *Enumeration {
	t.Helper()
	index := slices.IndexFunc(model.Enumerations, func(e Enumeration) bool { return e.Name == name })
	if index < 0 {
		t.Fatalf("enumeration %q not found", name)
	}
	return &model.Enumerations[index]
}

func aliasNamed(t *testing.T, model *Model, name string) *TypeAlias {
	t.Helper()
	index := slices.IndexFunc(model.TypeAliases, func(a TypeAlias) bool { return a.Name == name })
	if index < 0 {
		t.Fatalf("alias %q not found", name)
	}
	return &model.TypeAliases[index]
}

func requestNamed(t *testing.T, model *Model, method string) *Request {
	t.Helper()
	index := slices.IndexFunc(model.Requests, func(r Request) bool { return r.Method == method })
	if index < 0 {
		t.Fatalf("request %q not found", method)
	}
	return &model.Requests[index]
}

func notificationNamed(t *testing.T, model *Model, method string) *Notification {
	t.Helper()
	index := slices.IndexFunc(model.Notifications, func(n Notification) bool { return n.Method == method })
	if index < 0 {
		t.Fatalf("notification %q not found", method)
	}
	return &model.Notifications[index]
}

func propertyNamed(t *testing.T, s *Structure, name string) *Property {
	t.Helper()
	index := slices.IndexFunc(s.Properties, func(p Property) bool { return p.Name == name })
	if index < 0 {
		t.Fatalf("property %q not found in %q", name, s.Name)
	}
	return &s.Properties[index]
}

func countOrTypes(model *Model) int {
	count := 0
	var walk func(*Type)
	walk = func(t *Type) {
		if t == nil {
			return
		}
		if t.Kind == KindOr {
			count++
		}
		walk(t.Element)
		walk(t.Key)
		walk(t.MapValue)
		for i := range t.Items {
			walk(&t.Items[i])
		}
		if t.Literal != nil {
			for i := range t.Literal.Properties {
				walk(&t.Literal.Properties[i].Type)
			}
		}
	}
	for i := range model.Requests {
		r := &model.Requests[i]
		walk(r.Params)
		walk(r.Result)
		walk(r.PartialResult)
		walk(r.ErrorData)
		walk(r.RegistrationOptions)
	}
	for i := range model.Notifications {
		n := &model.Notifications[i]
		walk(n.Params)
		walk(n.RegistrationOptions)
	}
	for i := range model.Structures {
		s := &model.Structures[i]
		for j := range s.Extends {
			walk(&s.Extends[j])
		}
		for j := range s.Mixins {
			walk(&s.Mixins[j])
		}
		for j := range s.Properties {
			walk(&s.Properties[j].Type)
		}
	}
	for i := range model.Enumerations {
		walk(&model.Enumerations[i].Type)
	}
	for i := range model.TypeAliases {
		walk(&model.TypeAliases[i].Type)
	}
	return count
}
