package main

import (
	"bytes"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/phillarmonic/parlando-lsp/internal/gen"
	"github.com/phillarmonic/parlando-lsp/internal/metamodel"
)

type fixtureOptions struct {
	skipTypes   map[string]bool
	skipMethods map[string]bool
	extra       string
}

type fixture struct {
	models   map[string]*metamodel.Model
	packages map[string]*fixtureOptions
	gating   map[string]gen.GatingDecision
}

func baseString() metamodel.Type {
	return metamodel.Type{Kind: metamodel.KindBase, Name: metamodel.BaseString}
}

func refType(name string) *metamodel.Type {
	t := metamodel.Type{Kind: metamodel.KindReference, Name: name}
	return &t
}

func fixtureModel(version string, newer bool) *metamodel.Model {
	structures := []metamodel.Structure{{
		Name: "Outer",
		Properties: []metamodel.Property{
			{Name: "value", Type: baseString()},
			{Name: "label", Optional: true, Type: baseString()},
		},
	}}
	enumerations := []metamodel.Enumeration{{
		Name: "Mode",
		Type: baseString(),
		Values: []metamodel.EnumerationEntry{
			{Name: "On", Value: "on"},
			{Name: "Off", Value: "off"},
		},
	}}
	if newer {
		enumerations = append(enumerations, metamodel.Enumeration{
			Name: "NewOnly",
			Type: baseString(),
			Values: []metamodel.EnumerationEntry{
				{Name: "One", Value: "one"},
			},
		})
	}
	return &metamodel.Model{
		MetaData:     metamodel.MetaData{Version: version + ".0"},
		Structures:   structures,
		Enumerations: enumerations,
		TypeAliases: []metamodel.TypeAlias{
			{Name: "Text", Type: baseString()},
			{
				Name: "Choice",
				Type: metamodel.Type{
					Kind: metamodel.KindOr,
					Items: []metamodel.Type{
						baseString(),
						{Kind: metamodel.KindBase, Name: metamodel.BaseInteger},
					},
				},
			},
		},
		Requests: []metamodel.Request{{
			Method:           "sample/request",
			MessageDirection: metamodel.ClientToServer,
			Params:           refType("Outer"),
			Result:           refType("Outer"),
		}},
		Notifications: []metamodel.Notification{{
			Method:           "sample/notify",
			MessageDirection: metamodel.ServerToClient,
			Params:           refType("Outer"),
		}},
	}
}

func newFixture() *fixture {
	return &fixture{
		models: map[string]*metamodel.Model{
			metamodel.V317: fixtureModel(metamodel.V317, false),
			metamodel.V318: fixtureModel(metamodel.V318, true),
		},
		packages: map[string]*fixtureOptions{
			metamodel.V317: {},
			metamodel.V318: {},
		},
		gating: map[string]gen.GatingDecision{},
	}
}

func (f *fixture) snapshot() snapshot {
	packages := make(map[string]map[string]string, len(f.models))
	for _, version := range metamodel.Versions() {
		opts := f.packages[version]
		src := renderFixturePackage(version, f.models[version], opts.skipTypes, opts.skipMethods)
		if opts.extra != "" {
			src += "\n" + opts.extra
		}
		packages[version] = map[string]string{"fixture_gen.go": src}
	}
	return snapshot{models: f.models, packages: packages, gating: f.gating}
}

func renderFixturePackage(version string, m *metamodel.Model, skipTypes, skipMethods map[string]bool) string {
	idx := newModelIndex(m)
	var b strings.Builder
	fmt.Fprintf(&b, "package lsp%s\n\n", strings.ReplaceAll(version, ".", ""))
	for i := range m.Structures {
		s := &m.Structures[i]
		goName := gen.Exported(s.Name)
		if skipTypes[goName] {
			continue
		}
		props, err := idx.flattened(s.Name)
		if err != nil {
			panic(err)
		}
		if len(props) == 0 {
			fmt.Fprintf(&b, "type %s struct{}\n\n", goName)
			continue
		}
		fmt.Fprintf(&b, "type %s struct {\n", goName)
		for j := range props {
			p := &props[j]
			tag := p.Name
			if p.Optional {
				tag += ",omitzero"
			}
			fmt.Fprintf(&b, "\t%s string \x60json:%q\x60\n", gen.Exported(p.Name), tag)
		}
		b.WriteString("}\n\n")
	}
	for i := range m.Enumerations {
		e := &m.Enumerations[i]
		goName := gen.Exported(e.Name)
		if skipTypes[goName] {
			continue
		}
		fmt.Fprintf(&b, "type %s string\n\n", goName)
		for _, value := range e.Values {
			constName := goName + gen.Exported(value.Name)
			fmt.Fprintf(&b, "const %s %s = %s\n", constName, goName, strconv.Quote(fmt.Sprint(value.Value)))
		}
		b.WriteString("\n")
	}
	for i := range m.TypeAliases {
		a := &m.TypeAliases[i]
		goName := gen.Exported(a.Name)
		if skipTypes[goName] {
			continue
		}
		if isOrTypeAlias(a) {
			fmt.Fprintf(&b, "type %s struct {\n\tValue any\n}\n\n", goName)
			continue
		}
		fmt.Fprintf(&b, "type %s = string\n\n", goName)
	}
	for i := range m.Requests {
		r := &m.Requests[i]
		if skipMethods[r.Method] {
			continue
		}
		ident := gen.Exported(strings.TrimPrefix(r.Method, "$/"))
		fmt.Fprintf(&b, "var %s = protocol.NewRequest[any, any](protocol.MethodMeta{\n\tMethod: %q,\n\tDirection: protocol.ClientToServer,\n})\n\n", ident, r.Method)
	}
	for i := range m.Notifications {
		n := &m.Notifications[i]
		if skipMethods[n.Method] {
			continue
		}
		ident := gen.Exported(strings.TrimPrefix(n.Method, "$/"))
		fmt.Fprintf(&b, "var %s = protocol.NewNotification[any](protocol.MethodMeta{\n\tMethod: %q,\n\tDirection: protocol.ServerToClient,\n})\n\n", ident, n.Method)
	}
	return b.String()
}

func findStructure(m *metamodel.Model, name string) *metamodel.Structure {
	for i := range m.Structures {
		if m.Structures[i].Name == name {
			return &m.Structures[i]
		}
	}
	return nil
}

func findProperty(s *metamodel.Structure, name string) *metamodel.Property {
	for i := range s.Properties {
		if s.Properties[i].Name == name {
			return &s.Properties[i]
		}
	}
	return nil
}

func requireFinding(t *testing.T, findings []string, needles ...string) {
	t.Helper()
	for _, finding := range findings {
		matched := true
		for _, needle := range needles {
			if !strings.Contains(finding, needle) {
				matched = false
				break
			}
		}
		if matched {
			return
		}
	}
	t.Fatalf("no finding contains %q; findings:\n%s", needles, strings.Join(findings, "\n"))
}

func checkFixture(t *testing.T, f *fixture) []string {
	t.Helper()
	findings, err := checkSnapshot(f.snapshot())
	if err != nil {
		t.Fatalf("checkSnapshot: %v", err)
	}
	return findings
}

func TestValidFixturePasses(t *testing.T) {
	if findings := checkFixture(t, newFixture()); len(findings) != 0 {
		t.Fatalf("valid fixture findings = %v", findings)
	}
}

func TestMissingGeneratedDeclarations(t *testing.T) {
	tests := []struct {
		name    string
		mutate  func(*fixture)
		needles []string
	}{
		{
			name:    "structure",
			mutate:  func(f *fixture) { f.packages[metamodel.V318].skipTypes = map[string]bool{"Outer": true} },
			needles: []string{"3.18", "structure Outer", "missing generated declaration"},
		},
		{
			name:    "enumeration",
			mutate:  func(f *fixture) { f.packages[metamodel.V318].skipTypes = map[string]bool{"Mode": true} },
			needles: []string{"3.18", "enumeration Mode", "missing generated declaration"},
		},
		{
			name:    "or-type",
			mutate:  func(f *fixture) { f.packages[metamodel.V318].skipTypes = map[string]bool{"Choice": true} },
			needles: []string{"3.18", "or-type Choice", "missing generated declaration"},
		},
		{
			name:    "method descriptor",
			mutate:  func(f *fixture) { f.packages[metamodel.V318].skipMethods = map[string]bool{"sample/request": true} },
			needles: []string{"3.18", "request sample/request", "missing generated descriptor"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture()
			tc.mutate(f)
			requireFinding(t, checkFixture(t, f), tc.needles...)
		})
	}
}

func TestDeclarationLeakingAcrossVersions(t *testing.T) {
	f := newFixture()
	f.packages[metamodel.V317].extra = "type NewOnly string\n"
	requireFinding(t, checkFixture(t, f), "3.17", "NewOnly", "leaks from the other LSP version")
}

func TestSupersetViolations(t *testing.T) {
	t.Run("removed property", func(t *testing.T) {
		f := newFixture()
		outer := findStructure(f.models[metamodel.V318], "Outer")
		outer.Properties = outer.Properties[:1]
		requireFinding(t, checkFixture(t, f), "3.18", "structure Outer", "label", "removed")
	})
	t.Run("narrowed property", func(t *testing.T) {
		f := newFixture()
		prop := findProperty(findStructure(f.models[metamodel.V317], "Outer"), "value")
		prop.Type = metamodel.Type{
			Kind: metamodel.KindOr,
			Items: []metamodel.Type{
				baseString(),
				{Kind: metamodel.KindBase, Name: metamodel.BaseInteger},
			},
		}
		requireFinding(t, checkFixture(t, f), "3.18", "Outer.value", "narrowed")
	})
	t.Run("optional property made required", func(t *testing.T) {
		f := newFixture()
		prop := findProperty(findStructure(f.models[metamodel.V318], "Outer"), "label")
		prop.Optional = false
		requireFinding(t, checkFixture(t, f), "3.18", "structure Outer", "label", "made required")
	})
}

func TestDeltaEntryWithoutGatingDecision(t *testing.T) {
	f := newFixture()
	outer := findStructure(f.models[metamodel.V318], "Outer")
	outer.Properties = append(outer.Properties, metamodel.Property{
		Name:     "added",
		Optional: true,
		Type:     baseString(),
	})
	requireFinding(t, checkFixture(t, f), "3.18", "property:Outer.added", "no gating decision")
}

func TestFailureExitCodeReportsVersionAndDeclaration(t *testing.T) {
	f := newFixture()
	f.packages[metamodel.V318].skipTypes = map[string]bool{"Outer": true}
	var stdout, stderr bytes.Buffer
	code := checkAndReport(f.snapshot(), &stdout, &stderr)
	if code != 1 {
		t.Fatalf("exit = %d, stdout = %s, stderr = %s", code, stdout.String(), stderr.String())
	}
	if !strings.Contains(stderr.String(), "metacheck: 3.18:") ||
		!strings.Contains(stderr.String(), "structure Outer") {
		t.Fatalf("stderr = %s", stderr.String())
	}
}

func TestRepositoryTreePasses(t *testing.T) {
	repoRoot := filepath.Join("..", "..")
	var stdout, stderr bytes.Buffer
	if code := run([]string{"-root", repoRoot}, &stdout, &stderr); code != 0 {
		t.Fatalf("run exit = %d, stdout = %s, stderr = %s", code, stdout.String(), stderr.String())
	}
	if !strings.Contains(stdout.String(), "match the metaModels") {
		t.Fatalf("stdout = %s", stdout.String())
	}
}
