package main

import (
	"errors"
	"fmt"
	"strings"
)

const (
	modulePath         = "github.com/phillarmonic/parlando-lsp"
	jsonettoImportPath = "github.com/concertalis/jsonetto"
	lsp317Package      = "protocol/lsp317"
)

// packageRule describes the module imports one package may use. Standard
// library imports are always allowed except for the global forbidden list.
type packageRule struct {
	pattern       string
	allowed       []string
	allowJsonetto bool
}

var tinyExampleAllowed = []string{
	"jsonrpc",
	"transport",
	"protocol",
	"protocol/lsp317",
	"protocol/lsp318",
	"document",
	"workspace",
	"server",
	"feature/*",
	"examples/tiny-lsp/tiny",
}

var importRules = []packageRule{
	{
		pattern:       "jsonrpc",
		allowJsonetto: true,
	},
	{
		pattern:       "protocol",
		allowJsonetto: true,
	},
	{
		pattern:       "protocol/lsp317",
		allowed:       []string{"protocol"},
		allowJsonetto: true,
	},
	{
		pattern:       "protocol/lsp318",
		allowed:       []string{"protocol"},
		allowJsonetto: true,
	},
	{
		pattern: "transport",
	},
	{
		pattern: "document",
		allowed: []string{"protocol", "protocol/lsp318"},
	},
	{
		pattern: "workspace",
		allowed: []string{"protocol", "protocol/lsp318", "document"},
	},
	{
		pattern:       "server",
		allowed:       []string{"jsonrpc", "transport", "protocol", "protocol/lsp318", "document", "workspace", "internal/version"},
		allowJsonetto: true,
	},
	{
		pattern:       "feature/*",
		allowed:       []string{"server", "protocol", "protocol/lsp318", "document", "workspace"},
		allowJsonetto: true,
	},
	{
		pattern: "examples/tiny-lsp",
		allowed: tinyExampleAllowed,
	},
	{
		pattern: "examples/tiny-lsp/*",
		allowed: tinyExampleAllowed,
	},
	{
		pattern:       "bench",
		allowed:       []string{"jsonrpc", "transport", "protocol", "protocol/lsp318", "document", "workspace", "server", "feature/*"},
		allowJsonetto: true,
	},
	{
		pattern: "internal/version",
	},
	{
		pattern: "internal/metamodel",
	},
	{
		pattern: "internal/gen",
		allowed: []string{"internal/metamodel"},
	},
	{
		pattern: "cmd/parlando-gen",
		allowed: []string{"internal/gen", "internal/metamodel"},
	},
	{
		pattern:       "tools/*",
		allowed:       []string{"*"},
		allowJsonetto: true,
	},
}

var knownJSONLibraries = map[string]struct{}{
	"github.com/bytedance/sonic":         {},
	"github.com/francoispqt/gojay":       {},
	"github.com/go-json-experiment/json": {},
	"github.com/goccy/go-json":           {},
	"github.com/json-iterator/go":        {},
	"github.com/segmentio/encoding/json": {},
	"github.com/tidwall/gjson":           {},
	"github.com/tidwall/sjson":           {},
	"github.com/ugorji/go/codec":         {},
	"github.com/valyala/fastjson":        {},
	"github.com/buger/jsonparser":        {},
}

func forbiddenImportReason(importPath string) string {
	switch importPath {
	case "unsafe":
		return "unsafe is forbidden"
	case "C":
		return "cgo (import \"C\") is forbidden"
	case "encoding/json":
		return "encoding/json v1 is forbidden; use Jsonetto or encoding/json/v2 / encoding/json/jsontext"
	}
	if _, ok := knownJSONLibraries[importPath]; ok {
		return fmt.Sprintf("non-Jsonetto JSON import %q is forbidden", importPath)
	}
	return ""
}

func checkImport(relPkg, importPath string, testFile bool) error {
	if reason := forbiddenImportReason(importPath); reason != "" {
		return errors.New(reason)
	}
	if strings.HasPrefix(importPath, ".") || strings.HasPrefix(importPath, "/") {
		return errors.New("relative and absolute import paths are forbidden")
	}
	if isStandardLibrary(importPath) {
		return nil
	}

	rule, ok := ruleFor(relPkg)
	if !ok {
		return fmt.Errorf("package %q is not in the dependency matrix", relPkg)
	}

	if importPath == modulePath || strings.HasPrefix(importPath, modulePath+"/") {
		relImport := strings.TrimPrefix(importPath, modulePath)
		relImport = strings.TrimPrefix(relImport, "/")
		if relImport == lsp317Package && !testFile && isLibraryPackage(relPkg) {
			return errors.New("protocol/lsp317 is imported only by _test.go files in library packages")
		}
		if testFile && (relImport == relPkg || relImport == lsp317Package) {
			return nil
		}
		if matchesAllowed(relImport, rule.allowed) {
			return nil
		}
		return fmt.Errorf("%q is not an allowed import for package %s", importPath, relPkg)
	}

	if importPath == jsonettoImportPath || strings.HasPrefix(importPath, jsonettoImportPath+"/") {
		if !rule.allowJsonetto {
			return fmt.Errorf("import of Jsonetto package %q is not allowed for package %s", importPath, relPkg)
		}
		return nil
	}

	return fmt.Errorf("unapproved third-party import %q; only Jsonetto v0.2.0 is allowed", importPath)
}

func ruleFor(relPkg string) (packageRule, bool) {
	for _, rule := range importRules {
		if matchesRulePattern(rule.pattern, relPkg) {
			return rule, true
		}
	}
	return packageRule{}, false
}

func matchesRulePattern(pattern, relPkg string) bool {
	if base, ok := strings.CutSuffix(pattern, "/*"); ok {
		return strings.HasPrefix(relPkg, base+"/")
	}
	return pattern == relPkg
}

func matchesAllowed(relImport string, patterns []string) bool {
	for _, pattern := range patterns {
		if pattern == "*" {
			return true
		}
		if prefix, ok := strings.CutSuffix(pattern, "*"); ok {
			if strings.HasPrefix(relImport, prefix) {
				return true
			}
			continue
		}
		if relImport == pattern {
			return true
		}
	}
	return false
}

func isStandardLibrary(importPath string) bool {
	first, _, _ := strings.Cut(importPath, "/")
	return first != "" && !strings.Contains(first, ".")
}

func isLibraryPackage(relPkg string) bool {
	switch relPkg {
	case "jsonrpc", "protocol", "protocol/lsp317", "protocol/lsp318", "transport", "document", "workspace", "server":
		return true
	}
	return strings.HasPrefix(relPkg, "feature/")
}
