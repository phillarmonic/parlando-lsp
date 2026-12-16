package main

import (
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

type packageAPI struct {
	Path         string
	Declarations []string
}

func extractPackage(root, relPkg string) (packageAPI, error) {
	dir := filepath.Join(root, filepath.FromSlash(relPkg))
	entries, err := os.ReadDir(dir)
	if err != nil {
		return packageAPI{}, fmt.Errorf("read package %s: %w", relPkg, err)
	}
	fset := token.NewFileSet()
	declSet := make(map[string]struct{})
	pkgName := ""
	for _, entry := range entries {
		if entry.IsDir() || !isGoSourceFile(entry.Name()) {
			continue
		}
		filePath := filepath.Join(dir, entry.Name())
		parsed, parseErr := parser.ParseFile(fset, filePath, nil, parser.SkipObjectResolution)
		if parseErr != nil {
			return packageAPI{}, fmt.Errorf("parse %s/%s: %w", relPkg, entry.Name(), parseErr)
		}
		if pkgName == "" {
			pkgName = parsed.Name.Name
		} else if parsed.Name.Name != pkgName {
			return packageAPI{}, fmt.Errorf("package %s has multiple package names: %s and %s", relPkg, pkgName, parsed.Name.Name)
		}
		if declErr := collectFileDeclarations(fset, parsed, declSet); declErr != nil {
			return packageAPI{}, fmt.Errorf("extract %s/%s: %w", relPkg, entry.Name(), declErr)
		}
	}
	declarations := make([]string, 0, len(declSet))
	for declaration := range declSet {
		declarations = append(declarations, declaration)
	}
	slices.Sort(declarations)
	return packageAPI{Declarations: declarations, Path: relPkg}, nil
}

func collectFileDeclarations(fset *token.FileSet, file *ast.File, out map[string]struct{}) error {
	for _, declaration := range file.Decls {
		switch decl := declaration.(type) {
		case *ast.GenDecl:
			switch decl.Tok {
			case token.TYPE:
				for _, spec := range decl.Specs {
					typeSpec, ok := spec.(*ast.TypeSpec)
					if !ok || !typeSpec.Name.IsExported() {
						continue
					}
					rendered, err := renderNode(fset, typeSpec)
					if err != nil {
						return err
					}
					out["type "+rendered] = struct{}{}
				}
			case token.CONST, token.VAR:
				keyword := decl.Tok.String()
				for _, spec := range decl.Specs {
					valueSpec, ok := spec.(*ast.ValueSpec)
					if !ok {
						continue
					}
					rendered, err := renderValueSpec(fset, keyword, valueSpec)
					if err != nil {
						return err
					}
					for _, line := range rendered {
						out[line] = struct{}{}
					}
				}
			}
		case *ast.FuncDecl:
			if !decl.Name.IsExported() {
				continue
			}
			signature := *decl
			signature.Body = nil
			signature.Doc = nil
			rendered, err := renderNode(fset, &signature)
			if err != nil {
				return err
			}
			out[rendered] = struct{}{}
		}
	}
	return nil
}

func renderValueSpec(fset *token.FileSet, keyword string, spec *ast.ValueSpec) ([]string, error) {
	typeText := ""
	if spec.Type != nil {
		renderedType, err := renderNode(fset, spec.Type)
		if err != nil {
			return nil, err
		}
		typeText = " " + renderedType
	}
	rendered := make([]string, 0, len(spec.Names))
	for index, name := range spec.Names {
		if !name.IsExported() {
			continue
		}
		var line strings.Builder
		line.WriteString(keyword)
		line.WriteByte(' ')
		line.WriteString(name.Name)
		line.WriteString(typeText)
		values := valueExpressions(spec.Values, index, len(spec.Names))
		if len(values) > 0 {
			line.WriteString(" = ")
			for valueIndex, value := range values {
				if valueIndex > 0 {
					line.WriteString(", ")
				}
				renderedValue, err := renderNode(fset, value)
				if err != nil {
					return nil, err
				}
				line.WriteString(renderedValue)
			}
		}
		rendered = append(rendered, line.String())
	}
	return rendered, nil
}

func valueExpressions(values []ast.Expr, index, nameCount int) []ast.Expr {
	if len(values) == 0 {
		return nil
	}
	if len(values) == nameCount {
		return values[index : index+1]
	}
	return values
}

func renderNode(fset *token.FileSet, node any) (string, error) {
	var buf strings.Builder
	if err := format.Node(&buf, fset, node); err != nil {
		return "", err
	}
	return strings.TrimSpace(buf.String()), nil
}
