package main

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"reflect"
	"slices"
	"strconv"
	"strings"
)

type declKind int

const (
	declOther declKind = iota
	declStruct
	declAlias
	declOrType
	declEnum
)

type fieldDecl struct {
	GoName   string
	JSONName string
	Optional bool
}

type typeDecl struct {
	Name       string
	Underlying string
	File       string
	Fields     []fieldDecl
	Kind       declKind
}

type descriptorDecl struct {
	VarName      string
	Method       string
	File         string
	Notification bool
}

// packageDecls is the parsed view of one generated protocol package.
type packageDecls struct {
	Types          map[string][]typeDecl
	Structs        map[string][]typeDecl
	OrTypes        map[string][]typeDecl
	Enums          map[string][]typeDecl
	Aliases        map[string][]typeDecl
	Descriptors    map[string][]descriptorDecl
	DescriptorVars map[string][]descriptorDecl
	TopLevel       map[string]int
	Constants      map[string]int
	Version        string
	TypeList       []typeDecl
}

func newPackageDecls(version string) *packageDecls {
	return &packageDecls{
		Version:        version,
		Types:          map[string][]typeDecl{},
		Structs:        map[string][]typeDecl{},
		OrTypes:        map[string][]typeDecl{},
		Enums:          map[string][]typeDecl{},
		Aliases:        map[string][]typeDecl{},
		Descriptors:    map[string][]descriptorDecl{},
		DescriptorVars: map[string][]descriptorDecl{},
		TopLevel:       map[string]int{},
		Constants:      map[string]int{},
	}
}

func parsePackage(version string, files map[string]string) (*packageDecls, error) {
	if len(files) == 0 {
		return nil, fmt.Errorf("no generated Go source files for LSP %s", version)
	}
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	slices.Sort(names)

	out := newPackageDecls(version)
	fset := token.NewFileSet()
	for _, name := range names {
		file, err := parser.ParseFile(fset, version+"/"+name, files[name], 0)
		if err != nil {
			return nil, fmt.Errorf("parse generated %s file %s: %w", version, name, err)
		}
		if err := collectFileDecls(out, name, file); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func collectFileDecls(out *packageDecls, fileName string, file *ast.File) error {
	for _, decl := range file.Decls {
		switch d := decl.(type) {
		case *ast.GenDecl:
			switch d.Tok {
			case token.TYPE:
				for _, spec := range d.Specs {
					ts, ok := spec.(*ast.TypeSpec)
					if !ok {
						continue
					}
					td := parseTypeSpec(fileName, ts)
					out.Types[td.Name] = append(out.Types[td.Name], td)
					out.TypeList = append(out.TypeList, td)
					switch td.Kind {
					case declStruct:
						out.Structs[td.Name] = append(out.Structs[td.Name], td)
					case declOrType:
						out.OrTypes[td.Name] = append(out.OrTypes[td.Name], td)
					case declEnum:
						out.Enums[td.Name] = append(out.Enums[td.Name], td)
					case declAlias:
						out.Aliases[td.Name] = append(out.Aliases[td.Name], td)
					case declOther:
					}
					out.recordTopLevel(td.Name)
				}
			case token.CONST:
				for _, spec := range d.Specs {
					vs, ok := spec.(*ast.ValueSpec)
					if !ok {
						continue
					}
					for _, ident := range vs.Names {
						if ident.Name == "_" {
							continue
						}
						out.recordTopLevel(ident.Name)
						out.Constants[ident.Name]++
					}
				}
			case token.VAR:
				for _, spec := range d.Specs {
					vs, ok := spec.(*ast.ValueSpec)
					if !ok {
						continue
					}
					for i, ident := range vs.Names {
						if ident.Name == "_" {
							continue
						}
						out.recordTopLevel(ident.Name)
						if i >= len(vs.Values) {
							continue
						}
						desc, isDescriptor, err := extractDescriptor(fileName, ident.Name, vs.Values[i])
						if err != nil {
							return err
						}
						if !isDescriptor {
							continue
						}
						out.Descriptors[desc.Method] = append(out.Descriptors[desc.Method], desc)
						out.DescriptorVars[desc.VarName] = append(out.DescriptorVars[desc.VarName], desc)
					}
				}
			case token.IMPORT:
			}
		case *ast.FuncDecl:
			if d.Recv == nil && d.Name != nil && d.Name.Name != "_" {
				out.recordTopLevel(d.Name.Name)
			}
		}
	}
	return nil
}

func (p *packageDecls) recordTopLevel(name string) {
	p.TopLevel[name]++
}

func parseTypeSpec(fileName string, ts *ast.TypeSpec) typeDecl {
	td := typeDecl{Name: ts.Name.Name, File: fileName}
	if ts.Assign.IsValid() {
		td.Kind = declAlias
		return td
	}
	switch t := ts.Type.(type) {
	case *ast.StructType:
		fields := parseStructFields(t)
		if isOrTypeStruct(t, fields) {
			td.Kind = declOrType
			return td
		}
		td.Kind = declStruct
		td.Fields = fields
	case *ast.Ident:
		td.Kind = declEnum
		td.Underlying = t.Name
	default:
		td.Kind = declOther
	}
	return td
}

func parseStructFields(st *ast.StructType) []fieldDecl {
	if st.Fields == nil {
		return nil
	}
	var fields []fieldDecl
	for _, field := range st.Fields.List {
		jsonName := ""
		optional := false
		if field.Tag != nil {
			raw, err := strconv.Unquote(field.Tag.Value)
			if err == nil {
				if tag, ok := reflect.StructTag(raw).Lookup("json"); ok {
					name, opts, _ := strings.Cut(tag, ",")
					jsonName = name
					for opt := range strings.SplitSeq(opts, ",") {
						if opt == "omitzero" {
							optional = true
						}
					}
				}
			}
		}
		if len(field.Names) == 0 {
			fields = append(fields, fieldDecl{GoName: exprName(field.Type), JSONName: jsonName, Optional: optional})
			continue
		}
		for _, name := range field.Names {
			fields = append(fields, fieldDecl{GoName: name.Name, JSONName: jsonName, Optional: optional})
		}
	}
	return fields
}

func isOrTypeStruct(st *ast.StructType, fields []fieldDecl) bool {
	return len(st.Fields.List) == 1 &&
		len(fields) == 1 &&
		fields[0].GoName == "Value" &&
		fields[0].JSONName == "" &&
		isAnyExpr(st.Fields.List[0].Type)
}

func isAnyExpr(expr ast.Expr) bool {
	switch t := expr.(type) {
	case *ast.Ident:
		return t.Name == "any"
	case *ast.InterfaceType:
		return t.Methods == nil || len(t.Methods.List) == 0
	default:
		return false
	}
}

func exprName(expr ast.Expr) string {
	switch t := expr.(type) {
	case *ast.Ident:
		return t.Name
	case *ast.StarExpr:
		return "*" + exprName(t.X)
	case *ast.SelectorExpr:
		return exprName(t.X) + "." + t.Sel.Name
	default:
		return ""
	}
}

func extractDescriptor(fileName, varName string, value ast.Expr) (descriptorDecl, bool, error) {
	call, ok := value.(*ast.CallExpr)
	if !ok {
		return descriptorDecl{}, false, nil
	}
	switch calleeName(call.Fun) {
	case "NewRequest", "NewNotification":
	default:
		return descriptorDecl{}, false, nil
	}
	desc := descriptorDecl{
		VarName:      varName,
		Notification: calleeName(call.Fun) == "NewNotification",
		File:         fileName,
	}
	if len(call.Args) == 0 {
		return descriptorDecl{}, false, nil
	}
	lit, ok := call.Args[0].(*ast.CompositeLit)
	if !ok {
		return descriptorDecl{}, false, nil
	}
	for _, elt := range lit.Elts {
		kv, ok := elt.(*ast.KeyValueExpr)
		if !ok {
			continue
		}
		key, ok := kv.Key.(*ast.Ident)
		if !ok || key.Name != "Method" {
			continue
		}
		basic, ok := kv.Value.(*ast.BasicLit)
		if !ok || basic.Kind != token.STRING {
			return descriptorDecl{}, false, nil
		}
		method, err := strconv.Unquote(basic.Value)
		if err != nil {
			return descriptorDecl{}, false, fmt.Errorf("generated descriptor %s: invalid method string: %w", varName, err)
		}
		desc.Method = method
		return desc, true, nil
	}
	return descriptorDecl{}, false, nil
}

func calleeName(expr ast.Expr) string {
	switch e := expr.(type) {
	case *ast.IndexExpr:
		return calleeName(e.X)
	case *ast.IndexListExpr:
		return calleeName(e.X)
	case *ast.SelectorExpr:
		return e.Sel.Name
	case *ast.Ident:
		return e.Name
	case *ast.ParenExpr:
		return calleeName(e.X)
	default:
		return ""
	}
}
