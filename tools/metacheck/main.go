// Command metacheck verifies that the generated protocol packages cover the
// vendored 3.17 and 3.18 metaModels, keep generated names unique, enforce the
// 3.18 superset rule and give every version-delta entry a reviewed gating
// decision.
package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/phillarmonic/parlando-lsp/internal/gen"
	"github.com/phillarmonic/parlando-lsp/internal/metamodel"
)

func packageDirName(version string) string {
	return "lsp" + strings.ReplaceAll(version, ".", "")
}

func loadSnapshot(root string) (snapshot, error) {
	versions := metamodel.Versions()
	models := make(map[string]*metamodel.Model, len(versions))
	packages := make(map[string]map[string]string, len(versions))
	for _, version := range versions {
		m, err := metamodel.Load(version)
		if err != nil {
			return snapshot{}, err
		}
		models[version] = m

		dirName := packageDirName(version)
		dir := filepath.Join(root, "protocol", dirName)
		entries, err := os.ReadDir(dir)
		if err != nil {
			return snapshot{}, fmt.Errorf("read protocol/%s: %w", dirName, err)
		}
		files := make(map[string]string, len(entries))
		for _, entry := range entries {
			if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".go") || strings.HasSuffix(entry.Name(), "_test.go") {
				continue
			}
			//nolint:gosec // metacheck reads generated files beneath the repository root it is given.
			data, readErr := os.ReadFile(filepath.Join(dir, entry.Name()))
			if readErr != nil {
				return snapshot{}, fmt.Errorf("read protocol/%s/%s: %w", dirName, entry.Name(), readErr)
			}
			files[entry.Name()] = string(data)
		}
		packages[version] = files
	}
	return snapshot{models: models, packages: packages, gating: gen.ReviewedGating()}, nil
}

func checkAndReport(snap snapshot, stdout, stderr io.Writer) int {
	findings, err := checkSnapshot(snap)
	if err != nil {
		printTo(stderr, "metacheck: %v\n", err)
		return 2
	}
	if len(findings) == 0 {
		printTo(stdout, "metacheck: LSP 3.17 and 3.18 generated packages match the metaModels\n")
		return 0
	}
	for _, finding := range findings {
		printTo(stderr, "metacheck: %s\n", finding)
	}
	printTo(stderr, "metacheck: %d mismatch(es)\n", len(findings))
	return 1
}

func printTo(w io.Writer, format string, args ...any) {
	if _, err := fmt.Fprintf(w, format, args...); err != nil {
		return
	}
}

func run(args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("metacheck", flag.ContinueOnError)
	flags.SetOutput(stderr)
	root := flags.String("root", ".", "repository root")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	snap, err := loadSnapshot(*root)
	if err != nil {
		printTo(stderr, "metacheck: %v\n", err)
		return 2
	}
	return checkAndReport(snap, stdout, stderr)
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}
