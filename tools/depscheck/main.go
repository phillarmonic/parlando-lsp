package main

import (
	"cmp"
	"flag"
	"fmt"
	"go/parser"
	"go/token"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

type violation struct {
	File    string
	Package string
	Import  string
	Reason  string
	Test    bool
}

func (v violation) String() string {
	kind := "non-test"
	if v.Test {
		kind = "test"
	}
	pkg := v.Package
	if pkg == "" {
		pkg = "."
	}
	return fmt.Sprintf("%s: %s import in %s: %q: %s", v.File, kind, pkg, v.Import, v.Reason)
}

func checkRepository(root string) ([]violation, error) {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return nil, fmt.Errorf("resolve root: %w", err)
	}
	fset := token.NewFileSet()
	var violations []violation

	err = filepath.WalkDir(absRoot, func(filePath string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			if filePath != absRoot && shouldSkipDir(entry.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(entry.Name(), ".go") {
			return nil
		}
		relPath, relErr := filepath.Rel(absRoot, filePath)
		if relErr != nil {
			return relErr
		}
		relPath = filepath.ToSlash(relPath)
		relDir, relDirErr := filepath.Rel(absRoot, filepath.Dir(filePath))
		if relDirErr != nil {
			return relDirErr
		}
		relPkg := filepath.ToSlash(relDir)
		if relPkg == "." {
			relPkg = ""
		}
		testFile := strings.HasSuffix(entry.Name(), "_test.go")
		parsed, parseErr := parser.ParseFile(fset, filePath, nil, parser.ImportsOnly)
		if parseErr != nil {
			return fmt.Errorf("parse %s: %w", relPath, parseErr)
		}
		for _, spec := range parsed.Imports {
			importPath, unquoteErr := strconv.Unquote(spec.Path.Value)
			if unquoteErr != nil {
				return fmt.Errorf("parse import in %s: %w", relPath, unquoteErr)
			}
			importErr := checkImport(relPkg, importPath, testFile)
			if importErr != nil {
				violations = append(violations, violation{
					File:    relPath,
					Package: relPkg,
					Import:  importPath,
					Reason:  importErr.Error(),
					Test:    testFile,
				})
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	slices.SortFunc(violations, func(a, b violation) int {
		return cmp.Or(cmp.Compare(a.File, b.File), cmp.Compare(a.Import, b.Import))
	})
	return violations, nil
}

func shouldSkipDir(name string) bool {
	if strings.HasPrefix(name, ".") {
		return true
	}
	switch name {
	case "bin", "dist", "graphify-out", "node_modules", "site", "testdata", "vendor":
		return true
	}
	return false
}

func printTo(w io.Writer, format string, args ...any) {
	if _, err := fmt.Fprintf(w, format, args...); err != nil {
		return
	}
}

func run(args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("depscheck", flag.ContinueOnError)
	flags.SetOutput(stderr)
	root := flags.String("root", ".", "repository root")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	violations, err := checkRepository(*root)
	if err != nil {
		printTo(stderr, "depscheck: %v\n", err)
		return 2
	}
	if len(violations) == 0 {
		printTo(stdout, "depscheck: import matrix ok\n")
		return 0
	}
	for _, v := range violations {
		printTo(stderr, "%s\n", v)
	}
	printTo(stderr, "depscheck: %d violation(s)\n", len(violations))
	return 1
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}
