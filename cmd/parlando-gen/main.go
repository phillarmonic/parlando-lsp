// Command parlando-gen generates the protocol/lsp317 and protocol/lsp318 Go
// packages from the vendored LSP metaModels. It never uses the network.
package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"github.com/phillarmonic/parlando-lsp/internal/gen"
	"github.com/phillarmonic/parlando-lsp/internal/metamodel"
)

const (
	defaultOut       = "protocol"
	regenerateHint   = "run go run ./cmd/parlando-gen"
	checkSuccessText = "parlando-gen: generated protocol packages match\n"
)

type target struct {
	version string
	pkg     string
}

func defaultTargets() []target {
	return []target{
		{version: metamodel.V317, pkg: "lsp317"},
		{version: metamodel.V318, pkg: "lsp318"},
	}
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("parlando-gen", flag.ContinueOnError)
	flags.SetOutput(stderr)
	out := flags.String("out", defaultOut, "root directory containing the generated lsp317 and lsp318 packages")
	check := flags.Bool("check", false, "verify checked-in generated packages against a temporary regeneration")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	targets := defaultTargets()
	if *check {
		models, err := loadVendoredModels(targets)
		if err != nil {
			printTo(stderr, "parlando-gen: %v\n", err)
			return 2
		}
		findings, err := checkTree(*out, targets, models)
		if err != nil {
			printTo(stderr, "parlando-gen: %v\n", err)
			return 2
		}
		if len(findings) == 0 {
			printTo(stdout, "%s", checkSuccessText)
			return 0
		}
		for _, finding := range findings {
			printTo(stderr, "parlando-gen: %s: %s (%s)\n", finding.path, finding.problem, regenerateHint)
		}
		printTo(stderr, "parlando-gen: generated protocol packages are out of date; %s\n", regenerateHint)
		return 1
	}
	models, err := loadVendoredModels(targets)
	if err != nil {
		printTo(stderr, "parlando-gen: %v\n", err)
		return 2
	}
	if err := writeTree(*out, targets, models); err != nil {
		printTo(stderr, "parlando-gen: %v\n", err)
		return 2
	}
	printTo(stdout, "parlando-gen: wrote %d package(s) under %s\n", len(targets), *out)
	return 0
}

func printTo(w io.Writer, format string, args ...any) {
	if _, err := fmt.Fprintf(w, format, args...); err != nil {
		return
	}
}

func loadVendoredModels(targets []target) (map[string]*metamodel.Model, error) {
	models := make(map[string]*metamodel.Model, len(targets))
	for _, t := range targets {
		m, err := metamodel.Load(t.version)
		if err != nil {
			return nil, fmt.Errorf("load metaModel %s: %w", t.version, err)
		}
		models[t.version] = m
	}
	return models, nil
}

func generateFiles(t target, m *metamodel.Model) (map[string][]byte, error) {
	if m == nil {
		return nil, fmt.Errorf("%s: nil metaModel", t.version)
	}
	files, err := gen.Generate(m, t.pkg, t.version)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", t.version, err)
	}
	return files, nil
}

func writeTree(root string, targets []target, models map[string]*metamodel.Model) error {
	for _, t := range targets {
		m, ok := models[t.version]
		if !ok {
			return fmt.Errorf("missing model for %s", t.version)
		}
		files, err := generateFiles(t, m)
		if err != nil {
			return err
		}
		if err := writePackage(filepath.Join(root, t.pkg), files); err != nil {
			return err
		}
	}
	return nil
}

func writePackage(dir string, files map[string][]byte) error {
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return fmt.Errorf("create %s: %w", dir, err)
	}
	for _, name := range slices.Sorted(maps.Keys(files)) {
		//nolint:gosec // The generator owns its generated package directories.
		if err := os.WriteFile(filepath.Join(dir, name), files[name], 0o644); err != nil {
			return fmt.Errorf("write %s: %w", filepath.Join(dir, name), err)
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return fmt.Errorf("read %s: %w", dir, err)
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		if _, ok := files[entry.Name()]; ok {
			continue
		}
		if err := os.Remove(filepath.Join(dir, entry.Name())); err != nil {
			return fmt.Errorf("remove stale %s: %w", filepath.Join(dir, entry.Name()), err)
		}
	}
	return nil
}

type finding struct {
	path    string
	problem string
}

// checkTree regenerates the packages into a temporary directory and compares
// them byte for byte with the tree at root. It never writes to root.
func checkTree(root string, targets []target, models map[string]*metamodel.Model) ([]finding, error) {
	temp, err := os.MkdirTemp("", "parlando-gen-check-*")
	if err != nil {
		return nil, fmt.Errorf("create temporary directory: %w", err)
	}
	defer func() { _ = os.RemoveAll(temp) }()
	if err := writeTree(temp, targets, models); err != nil {
		return nil, err
	}
	var findings []finding
	for _, t := range targets {
		expectedDir := filepath.Join(temp, t.pkg)
		actualDir := filepath.Join(root, t.pkg)
		expected, err := readFiles(expectedDir)
		if err != nil {
			return nil, err
		}
		actual, err := readFiles(actualDir)
		if err != nil {
			return nil, err
		}
		relDir := t.pkg
		for _, name := range slices.Sorted(maps.Keys(expected)) {
			rel := filepath.ToSlash(filepath.Join(relDir, name))
			actualBytes, ok := actual[name]
			if !ok {
				findings = append(findings, finding{path: rel, problem: "missing generated file"})
				continue
			}
			if !bytes.Equal(expected[name], actualBytes) {
				findings = append(findings, finding{path: rel, problem: "generated file differs"})
			}
		}
		for _, name := range slices.Sorted(maps.Keys(actual)) {
			if _, ok := expected[name]; ok {
				continue
			}
			findings = append(findings, finding{
				path: filepath.ToSlash(filepath.Join(relDir, name)), problem: "unexpected generated file",
			})
		}
	}
	slices.SortFunc(findings, func(a, b finding) int {
		return bytes.Compare([]byte(a.path), []byte(b.path))
	})
	return findings, nil
}

func readFiles(dir string) (map[string][]byte, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return map[string][]byte{}, nil
		}
		return nil, fmt.Errorf("read %s: %w", dir, err)
	}
	files := make(map[string][]byte, len(entries))
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		//nolint:gosec // The generated package directories are repository artifacts.
		data, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", filepath.Join(dir, entry.Name()), err)
		}
		files[entry.Name()] = data
	}
	return files, nil
}
