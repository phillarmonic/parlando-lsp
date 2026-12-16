package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeGoFixture(t *testing.T, root, relPath, pkg string, imports ...string) {
	t.Helper()
	var b strings.Builder
	fmt.Fprintf(&b, "package %s\n", pkg)
	if len(imports) > 0 {
		b.WriteString("import (\n")
		for _, importPath := range imports {
			fmt.Fprintf(&b, "\t%q\n", importPath)
		}
		b.WriteString(")\n")
	}
	fullPath := filepath.Join(root, filepath.FromSlash(relPath))
	if err := os.MkdirAll(filepath.Dir(fullPath), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", relPath, err)
	}
	if err := os.WriteFile(fullPath, []byte(b.String()), 0o644); err != nil {
		t.Fatalf("write %s: %v", relPath, err)
	}
}

func TestAllowedDeclaredPackageGraph(t *testing.T) {
	root := t.TempDir()
	fixtures := []struct {
		path    string
		pkg     string
		imports []string
	}{
		{"jsonrpc/message.go", "jsonrpc", []string{"fmt", "github.com/concertalis/jsonetto"}},
		{"protocol/version.go", "protocol", []string{"strings", "github.com/concertalis/jsonetto"}},
		{"protocol/lsp317/types.go", "lsp317", []string{"github.com/phillarmonic/parlando-lsp/protocol"}},
		{"protocol/lsp318/types.go", "lsp318", []string{"github.com/phillarmonic/parlando-lsp/protocol", "encoding/json/v2", "encoding/json/jsontext"}},
		{"transport/stdio.go", "transport", []string{"io", "os"}},
		{"document/text.go", "document", []string{"github.com/phillarmonic/parlando-lsp/protocol", "github.com/phillarmonic/parlando-lsp/protocol/lsp318"}},
		{"workspace/edit.go", "workspace", []string{"github.com/phillarmonic/parlando-lsp/protocol", "github.com/phillarmonic/parlando-lsp/protocol/lsp318", "github.com/phillarmonic/parlando-lsp/document"}},
		{"server/server.go", "server", []string{"github.com/phillarmonic/parlando-lsp/jsonrpc", "github.com/phillarmonic/parlando-lsp/transport", "github.com/phillarmonic/parlando-lsp/protocol", "github.com/phillarmonic/parlando-lsp/protocol/lsp318", "github.com/phillarmonic/parlando-lsp/document", "github.com/phillarmonic/parlando-lsp/workspace", "github.com/concertalis/jsonetto"}},
		{"feature/diagnostics/provider.go", "diagnostics", []string{"github.com/phillarmonic/parlando-lsp/server", "github.com/phillarmonic/parlando-lsp/protocol", "github.com/phillarmonic/parlando-lsp/protocol/lsp318", "github.com/phillarmonic/parlando-lsp/document", "github.com/phillarmonic/parlando-lsp/workspace"}},
		{"feature/hover/provider.go", "hover", []string{"github.com/phillarmonic/parlando-lsp/server"}},
		{"examples/tiny-lsp/main.go", "main", []string{"github.com/phillarmonic/parlando-lsp/server", "github.com/phillarmonic/parlando-lsp/protocol/lsp317"}},
		{"internal/version/version.go", "version", []string{"runtime"}},
		{"internal/metamodel/load.go", "metamodel", []string{"encoding/json/v2", "os"}},
		{"internal/gen/generate.go", "gen", []string{"github.com/phillarmonic/parlando-lsp/internal/metamodel"}},
		{"cmd/parlando-gen/main.go", "main", []string{"github.com/phillarmonic/parlando-lsp/internal/gen", "github.com/phillarmonic/parlando-lsp/internal/metamodel"}},
		{"tools/depscheck/main.go", "main", []string{"github.com/phillarmonic/parlando-lsp/internal/version", "github.com/concertalis/jsonetto"}},
		{"tools/metacheck/main.go", "main", []string{"github.com/phillarmonic/parlando-lsp/protocol/lsp318"}},
		{"bench/corpus.go", "bench", []string{"strings"}},
		{"bench/document_bench_test.go", "bench_test", []string{"testing", "github.com/phillarmonic/parlando-lsp/bench", "github.com/phillarmonic/parlando-lsp/document", "github.com/phillarmonic/parlando-lsp/protocol/lsp318"}},
		{"bench/dispatch_bench_test.go", "bench_test", []string{"testing", "github.com/phillarmonic/parlando-lsp/jsonrpc", "github.com/phillarmonic/parlando-lsp/server"}},
		{"server/server_test.go", "server", []string{"testing", "github.com/phillarmonic/parlando-lsp/protocol/lsp317"}},
		{"feature/hover/provider_test.go", "hover_test", []string{"testing", "github.com/phillarmonic/parlando-lsp/feature/hover", "github.com/phillarmonic/parlando-lsp/protocol/lsp317"}},
	}
	for _, fixture := range fixtures {
		writeGoFixture(t, root, fixture.path, fixture.pkg, fixture.imports...)
	}
	violations, err := checkRepository(root)
	if err != nil {
		t.Fatalf("checkRepository: %v", err)
	}
	if len(violations) != 0 {
		t.Fatalf("unexpected violations: %v", violations)
	}
}

func TestRejectsForbiddenEdges(t *testing.T) {
	tests := []struct {
		name string
		pkg  string
		file string
		imp  string
		want string
	}{
		{"jsonrpc imports protocol", "jsonrpc", "jsonrpc/message.go", "github.com/phillarmonic/parlando-lsp/protocol", "is not an allowed import for package jsonrpc"},
		{"protocol imports jsonrpc", "protocol", "protocol/version.go", "github.com/phillarmonic/parlando-lsp/jsonrpc", "is not an allowed import for package protocol"},
		{"protocol imports generated", "protocol", "protocol/version.go", "github.com/phillarmonic/parlando-lsp/protocol/lsp317", "protocol/lsp317 is imported only by _test.go files in library packages"},
		{"transport imports jsonetto", "transport", "transport/stdio.go", "github.com/concertalis/jsonetto", "import of Jsonetto package"},
		{"document imports workspace", "document", "document/text.go", "github.com/phillarmonic/parlando-lsp/workspace", "is not an allowed import for package document"},
		{"workspace imports server", "workspace", "workspace/edit.go", "github.com/phillarmonic/parlando-lsp/server", "is not an allowed import for package workspace"},
		{"server imports feature", "server", "server/server.go", "github.com/phillarmonic/parlando-lsp/feature/diagnostics", "is not an allowed import for package server"},
		{"feature imports feature", "hover", "feature/hover/provider.go", "github.com/phillarmonic/parlando-lsp/feature/diagnostics", "is not an allowed import for package feature/hover"},
		{"library imports tools", "jsonrpc", "jsonrpc/message.go", "github.com/phillarmonic/parlando-lsp/tools/depscheck", "is not an allowed import for package jsonrpc"},
		{"server non-test imports lsp317", "server", "server/server.go", "github.com/phillarmonic/parlando-lsp/protocol/lsp317", "protocol/lsp317"},
		{"feature non-test imports lsp317", "hover", "feature/hover/provider.go", "github.com/phillarmonic/parlando-lsp/protocol/lsp317", "protocol/lsp317"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			root := t.TempDir()
			writeGoFixture(t, root, test.file, test.pkg, test.imp)
			violations, err := checkRepository(root)
			if err != nil {
				t.Fatalf("checkRepository: %v", err)
			}
			if len(violations) == 0 {
				t.Fatalf("expected violation for %s importing %s", test.pkg, test.imp)
			}
			if !strings.Contains(violations[0].Reason, test.want) {
				t.Fatalf("violation %q does not contain %q", violations[0].Reason, test.want)
			}
		})
	}
}

func TestRejectsForbiddenGlobalImports(t *testing.T) {
	tests := []struct {
		name string
		file string
		pkg  string
		imp  string
	}{
		{"unsafe", "jsonrpc/message.go", "jsonrpc", "unsafe"},
		{"cgo", "transport/stdio.go", "transport", "C"},
		{"encoding json v1", "jsonrpc/message.go", "jsonrpc", "encoding/json"},
		{"third party json", "jsonrpc/message.go", "jsonrpc", "github.com/goccy/go-json"},
		{"unapproved module", "protocol/version.go", "protocol", "example.com/other"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			root := t.TempDir()
			writeGoFixture(t, root, test.file, test.pkg, test.imp)
			violations, err := checkRepository(root)
			if err != nil {
				t.Fatalf("checkRepository: %v", err)
			}
			if len(violations) == 0 {
				t.Fatalf("expected violation for import %q", test.imp)
			}
		})
	}
}

func TestAllowsApprovedJSONBaseImports(t *testing.T) {
	root := t.TempDir()
	writeGoFixture(t, root, "internal/metamodel/load.go", "metamodel", "encoding/json/v2", "encoding/json/jsontext")
	violations, err := checkRepository(root)
	if err != nil {
		t.Fatalf("checkRepository: %v", err)
	}
	if len(violations) != 0 {
		t.Fatalf("unexpected violations: %v", violations)
	}
}

func TestRepositoryPackageGraphPasses(t *testing.T) {
	violations, err := checkRepository(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("checkRepository: %v", err)
	}
	if len(violations) != 0 {
		t.Fatalf("repository violates dependency matrix: %v", violations)
	}
}

func TestRunExitCodes(t *testing.T) {
	validRoot := t.TempDir()
	writeGoFixture(t, validRoot, "jsonrpc/message.go", "jsonrpc", "fmt")
	var stdout, stderr bytes.Buffer
	if code := run([]string{"-root", validRoot}, &stdout, &stderr); code != 0 {
		t.Fatalf("valid root exit = %d, stderr = %s", code, stderr.String())
	}

	invalidRoot := t.TempDir()
	writeGoFixture(t, invalidRoot, "jsonrpc/message.go", "jsonrpc", "unsafe")
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"-root", invalidRoot}, &stdout, &stderr); code != 1 {
		t.Fatalf("invalid root exit = %d, stdout = %s", code, stdout.String())
	}
	if !strings.Contains(stderr.String(), "unsafe") {
		t.Fatalf("stderr does not name unsafe: %s", stderr.String())
	}
}
