package main

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/phillarmonic/parlando-lsp/internal/gen"
	"github.com/phillarmonic/parlando-lsp/internal/metamodel"
)

// snapshot is every input metacheck inspects: the vendored metaModels, the
// generated package sources per version and the reviewed gating table.
type snapshot struct {
	models   map[string]*metamodel.Model
	packages map[string]map[string]string
	gating   map[string]gen.GatingDecision
}

func checkSnapshot(s snapshot) ([]string, error) {
	oldModel := s.models[metamodel.V317]
	newModel := s.models[metamodel.V318]
	if oldModel == nil || newModel == nil {
		return nil, errors.New("both 3.17 and 3.18 metaModels are required")
	}
	versions := metamodel.Versions()
	parsed := make(map[string]*packageDecls, len(versions))
	indexes := map[string]*modelIndex{
		metamodel.V317: newModelIndex(oldModel),
		metamodel.V318: newModelIndex(newModel),
	}
	for _, version := range versions {
		m := s.models[version]
		if m == nil {
			return nil, fmt.Errorf("missing LSP %s metaModel", version)
		}
		pkg, err := parsePackage(version, s.packages[version])
		if err != nil {
			return nil, err
		}
		parsed[version] = pkg
		if indexes[version] == nil {
			indexes[version] = newModelIndex(m)
		}
	}

	var findings []string
	for _, version := range versions {
		checkGenerated(version, s.models[version], indexes[version], parsed[version], &findings)
	}
	checkLeaks(metamodel.V317, oldModel, newModel, parsed[metamodel.V317], &findings)
	checkLeaks(metamodel.V318, newModel, oldModel, parsed[metamodel.V318], &findings)
	checkSuperset(oldModel, newModel, indexes[metamodel.V317], indexes[metamodel.V318], &findings)

	deltaKeys, err := gen.VersionDeltaKeys(oldModel, newModel)
	if err != nil {
		findings = append(findings, fmt.Sprintf("%s: version delta: %v", metamodel.V318, err))
	} else {
		checkDeltaGating(deltaKeys, s.gating, &findings)
	}
	slices.Sort(findings)
	return slices.Compact(findings), nil
}

func checkGenerated(version string, m *metamodel.Model, idx *modelIndex, pkg *packageDecls, findings *[]string) {
	add := func(format string, args ...any) {
		*findings = append(*findings, fmt.Sprintf("%s: %s", version, fmt.Sprintf(format, args...)))
	}

	for _, name := range slices.Sorted(maps.Keys(pkg.TopLevel)) {
		if count := pkg.TopLevel[name]; count > 1 {
			add("generated name %s is declared %d times", name, count)
		}
	}
	for _, method := range slices.Sorted(maps.Keys(pkg.Descriptors)) {
		if count := len(pkg.Descriptors[method]); count > 1 {
			add("method %s has %d generated descriptors", method, count)
		}
	}

	for i := range m.Structures {
		s := &m.Structures[i]
		goName := gen.Exported(s.Name)
		decls := pkg.Structs[goName]
		if len(decls) == 0 {
			add("structure %s is missing generated declaration %s", s.Name, goName)
			continue
		}
		decl := decls[0]
		expected, err := idx.flattened(s.Name)
		if err != nil {
			add("structure %s: %v", s.Name, err)
			continue
		}
		expectedByName := make(map[string]metamodel.Property, len(expected))
		for j := range expected {
			expectedByName[expected[j].Name] = expected[j]
		}
		genFields := make(map[string]fieldDecl, len(decl.Fields))
		for _, field := range decl.Fields {
			if field.JSONName == "" {
				continue
			}
			if _, dup := genFields[field.JSONName]; dup {
				add("structure %s generates property %s more than once", s.Name, field.JSONName)
			}
			genFields[field.JSONName] = field
		}
		for j := range expected {
			prop := &expected[j]
			field, ok := genFields[prop.Name]
			if !ok {
				add("structure %s is missing generated property %s", s.Name, prop.Name)
				continue
			}
			if field.Optional != prop.Optional {
				add("structure %s property %s optionality mismatch: metaModel optional=%t, generated optional=%t", s.Name, prop.Name, prop.Optional, field.Optional)
			}
		}
		for _, field := range decl.Fields {
			if field.JSONName == "" {
				continue
			}
			if _, ok := expectedByName[field.JSONName]; !ok {
				add("structure %s has generated property %s not declared in the metaModel", s.Name, field.JSONName)
			}
		}
	}

	for i := range m.Enumerations {
		e := &m.Enumerations[i]
		goName := gen.Exported(e.Name)
		decls := pkg.Enums[goName]
		if len(decls) == 0 {
			add("enumeration %s is missing generated declaration %s", e.Name, goName)
			continue
		}
		decl := decls[0]
		if want := enumExpectedGoBase(e); want != "" && decl.Underlying != want {
			add("enumeration %s generated underlying type %s, want %s", e.Name, decl.Underlying, want)
		}
		for _, value := range e.Values {
			constName := goName + gen.Exported(value.Name)
			if pkg.Constants[constName] == 0 {
				add("enumeration %s is missing generated constant %s for value %s", e.Name, constName, value.Name)
			}
		}
	}

	for i := range m.TypeAliases {
		a := &m.TypeAliases[i]
		goName := gen.Exported(a.Name)
		if isOrTypeAlias(a) {
			if len(pkg.OrTypes[goName]) == 0 {
				add("or-type %s is missing generated declaration %s", a.Name, goName)
			}
			continue
		}
		if len(pkg.Aliases[goName]) == 0 {
			add("alias %s is missing generated declaration %s", a.Name, goName)
		}
	}

	expectedMethods := make(map[string]bool, len(m.Requests)+len(m.Notifications))
	for i := range m.Requests {
		r := &m.Requests[i]
		expectedMethods[r.Method] = true
		desc := pkg.Descriptors[r.Method]
		hasRequest := false
		hasNotification := false
		for _, d := range desc {
			if d.Notification {
				hasNotification = true
			} else {
				hasRequest = true
			}
		}
		if !hasRequest {
			if hasNotification {
				add("request %s has a notification descriptor instead of a request descriptor", r.Method)
			} else {
				add("request %s is missing generated descriptor", r.Method)
			}
		}
	}
	for i := range m.Notifications {
		n := &m.Notifications[i]
		expectedMethods[n.Method] = true
		desc := pkg.Descriptors[n.Method]
		hasRequest := false
		hasNotification := false
		for _, d := range desc {
			if d.Notification {
				hasNotification = true
			} else {
				hasRequest = true
			}
		}
		if !hasNotification {
			if hasRequest {
				add("notification %s has a request descriptor instead of a notification descriptor", n.Method)
			} else {
				add("notification %s is missing generated descriptor", n.Method)
			}
		}
	}
	for _, method := range slices.Sorted(maps.Keys(pkg.Descriptors)) {
		if !expectedMethods[method] {
			add("method %s is not declared in the LSP %s metaModel", method, version)
		}
	}
}

func checkLeaks(version string, ownModel, otherModel *metamodel.Model, pkg *packageDecls, findings *[]string) {
	ownNames := declaredGoNames(ownModel)
	otherNames := declaredGoNames(otherModel)
	for _, decl := range pkg.TypeList {
		// Structures and inline or-types can be synthesized for anonymous
		// metaModel literals, so a name also used by the other version is not
		// proof of a leak on its own. Enumerations, aliases and named or-type
		// declarations are emitted only from the model's own declarations.
		if decl.Kind == declStruct || decl.Kind == declOther {
			continue
		}
		if otherNames[decl.Name] && !ownNames[decl.Name] {
			*findings = append(*findings, fmt.Sprintf("%s: declaration %s leaks from the other LSP version", version, decl.Name))
		}
	}
}

func checkDeltaGating(deltaKeys []string, gating map[string]gen.GatingDecision, findings *[]string) {
	deltaSet := make(map[string]bool, len(deltaKeys))
	for _, key := range deltaKeys {
		deltaSet[key] = true
		if _, ok := gating[key]; !ok {
			*findings = append(*findings, fmt.Sprintf("%s: delta entry %s has no gating decision", metamodel.V318, key))
		}
	}
	for _, key := range slices.Sorted(maps.Keys(gating)) {
		decision := gating[key]
		if !deltaSet[key] {
			*findings = append(*findings, fmt.Sprintf("%s: gating decision %s has no matching delta entry", metamodel.V318, key))
		}
		if strings.TrimSpace(decision.Rationale) == "" {
			*findings = append(*findings, fmt.Sprintf("%s: gating decision %s must record a rationale", metamodel.V318, key))
		}
		if decision.Ungated && decision.ClientCapability != "" {
			*findings = append(*findings, fmt.Sprintf("%s: gating decision %s sets both ClientCapability and Ungated", metamodel.V318, key))
		}
		if !decision.Ungated && decision.ClientCapability == "" {
			*findings = append(*findings, fmt.Sprintf("%s: gating decision %s sets neither ClientCapability nor Ungated", metamodel.V318, key))
		}
	}
}
