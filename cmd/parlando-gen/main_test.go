package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/phillarmonic/parlando-lsp/internal/metamodel"
)

func TestRunWritesDeterministicTreeAndCheckPasses(t *testing.T) {
	root := t.TempDir()
	var stdout, stderr bytes.Buffer
	if code := run([]string{"-out", root}, &stdout, &stderr); code != 0 {
		t.Fatalf("generate exit = %d, stderr = %s", code, stderr.String())
	}
	first := snapshotTree(t, root)
	if _, ok := first[filepath.ToSlash(filepath.Join("lsp317", "structures_gen.go"))]; !ok {
		t.Fatal("generated tree is missing lsp317/structures_gen.go")
	}
	if _, ok := first[filepath.ToSlash(filepath.Join("lsp318", "structures_gen.go"))]; !ok {
		t.Fatal("generated tree is missing lsp318/structures_gen.go")
	}

	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"-out", root}, &stdout, &stderr); code != 0 {
		t.Fatalf("second generate exit = %d, stderr = %s", code, stderr.String())
	}
	second := snapshotTree(t, root)
	if len(first) != len(second) {
		t.Fatalf("file counts differ: %d vs %d", len(first), len(second))
	}
	for name, data := range first {
		if !bytes.Equal(data, second[name]) {
			t.Errorf("%s differs between generation runs", name)
		}
	}

	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"-out", root, "-check"}, &stdout, &stderr); code != 0 {
		t.Fatalf("check exit = %d, stderr = %s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "match") {
		t.Errorf("check stdout = %q, want success message", stdout.String())
	}
}

func TestCheckFailsForStaleAndMissingFiles(t *testing.T) {
	root := t.TempDir()
	var stdout, stderr bytes.Buffer
	if code := run([]string{"-out", root}, &stdout, &stderr); code != 0 {
		t.Fatalf("generate exit = %d, stderr = %s", code, stderr.String())
	}
	changed := filepath.Join(root, "lsp317", "doc.go")
	if err := os.WriteFile(changed, []byte("// hand edited\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"-out", root, "-check"}, &stdout, &stderr); code != 1 {
		t.Fatalf("stale check exit = %d, want 1; stderr = %s", code, stderr.String())
	}
	if !strings.Contains(stderr.String(), "lsp317/doc.go") || !strings.Contains(stderr.String(), "go run ./cmd/parlando-gen") {
		t.Errorf("stale check stderr = %q", stderr.String())
	}

	missing := filepath.Join(root, "lsp318", "enums_gen.go")
	if err := os.Remove(missing); err != nil {
		t.Fatal(err)
	}
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"-out", root, "-check"}, &stdout, &stderr); code != 1 {
		t.Fatalf("missing check exit = %d, want 1", code)
	}
	if !strings.Contains(stderr.String(), "lsp318/enums_gen.go") {
		t.Errorf("missing check stderr = %q", stderr.String())
	}
}

func TestCheckFailsWhenMetaModelChangesBeforeRegeneration(t *testing.T) {
	root := t.TempDir()
	targets := defaultTargets()
	models, err := loadVendoredModels(targets)
	if err != nil {
		t.Fatal(err)
	}
	if writeErr := writeTree(root, targets, models); writeErr != nil {
		t.Fatal(writeErr)
	}
	before := snapshotTree(t, root)

	changed, err := metamodel.Load(metamodel.V318)
	if err != nil {
		t.Fatal(err)
	}
	changed.Structures = append(changed.Structures, metamodel.Structure{
		Name: "AddedByMetaModelChange",
		Properties: []metamodel.Property{{
			Name: "value",
			Type: metamodel.Type{Kind: metamodel.KindBase, Name: metamodel.BaseString},
		}},
	})
	changedModels := map[string]*metamodel.Model{
		metamodel.V317: models[metamodel.V317],
		metamodel.V318: changed,
	}
	findings, err := checkTree(root, targets, changedModels)
	if err != nil {
		t.Fatal(err)
	}
	if len(findings) == 0 {
		t.Fatal("checkTree accepted a changed metaModel")
	}
	found := false
	for _, f := range findings {
		if f.path == "lsp318/structures_gen.go" && f.problem == "generated file differs" {
			found = true
		}
	}
	if !found {
		t.Fatalf("findings = %+v, want changed lsp318/structures_gen.go", findings)
	}
	after := snapshotTree(t, root)
	for name, data := range before {
		if !bytes.Equal(data, after[name]) {
			t.Errorf("checkTree mutated %s", name)
		}
	}
}

func snapshotTree(t *testing.T, root string) map[string][]byte {
	t.Helper()
	files := map[string][]byte{}
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		files[filepath.ToSlash(rel)] = data
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}
