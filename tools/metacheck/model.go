package main

import (
	"fmt"

	"github.com/phillarmonic/parlando-lsp/internal/gen"
	"github.com/phillarmonic/parlando-lsp/internal/metamodel"
)

// modelIndex gives fast lookup and flattened-property access over one
// metaModel version. Structure flattening matches parlando-gen: extends then
// mixins then own properties, with a redeclared property replacing the earlier
// one in place.
type modelIndex struct {
	model      *metamodel.Model
	structures map[string]*metamodel.Structure
	enums      map[string]*metamodel.Enumeration
	aliases    map[string]*metamodel.TypeAlias
	flatDone   map[string]bool
	flatProps  map[string][]metamodel.Property
	flatErr    map[string]error
}

func newModelIndex(m *metamodel.Model) *modelIndex {
	idx := &modelIndex{
		model:      m,
		structures: make(map[string]*metamodel.Structure, len(m.Structures)),
		enums:      make(map[string]*metamodel.Enumeration, len(m.Enumerations)),
		aliases:    make(map[string]*metamodel.TypeAlias, len(m.TypeAliases)),
		flatDone:   make(map[string]bool),
		flatProps:  make(map[string][]metamodel.Property),
		flatErr:    make(map[string]error),
	}
	for i := range m.Structures {
		idx.structures[m.Structures[i].Name] = &m.Structures[i]
	}
	for i := range m.Enumerations {
		idx.enums[m.Enumerations[i].Name] = &m.Enumerations[i]
	}
	for i := range m.TypeAliases {
		idx.aliases[m.TypeAliases[i].Name] = &m.TypeAliases[i]
	}
	return idx
}

func (idx *modelIndex) flattened(name string) ([]metamodel.Property, error) {
	if idx.flatDone[name] {
		return idx.flatProps[name], idx.flatErr[name]
	}
	s := idx.structures[name]
	if s == nil {
		return nil, fmt.Errorf("structure %s not found", name)
	}
	props, err := idx.flattenStruct(s, map[string]bool{})
	idx.flatDone[name] = true
	idx.flatProps[name] = props
	idx.flatErr[name] = err
	return props, err
}

func (idx *modelIndex) flattenStruct(s *metamodel.Structure, seen map[string]bool) ([]metamodel.Property, error) {
	if seen[s.Name] {
		return nil, fmt.Errorf("structure %s inherits from itself", s.Name)
	}
	seen[s.Name] = true
	defer delete(seen, s.Name)
	var props []metamodel.Property
	parents := append(append([]metamodel.Type{}, s.Extends...), s.Mixins...)
	for _, parent := range parents {
		if parent.Kind != metamodel.KindReference {
			return nil, fmt.Errorf("%s: cannot inherit from %s %q", s.Name, parent.Kind, parent.Name)
		}
		ps := idx.structures[parent.Name]
		if ps == nil {
			return nil, fmt.Errorf("%s: parent structure %s not found", s.Name, parent.Name)
		}
		inherited, err := idx.flattenStruct(ps, seen)
		if err != nil {
			return nil, err
		}
		props = mergeModelProperties(props, inherited)
	}
	return mergeModelProperties(props, s.Properties), nil
}

func mergeModelProperties(into, add []metamodel.Property) []metamodel.Property {
	for _, p := range add {
		replaced := false
		for i := range into {
			if into[i].Name == p.Name {
				into[i] = p
				replaced = true
				break
			}
		}
		if !replaced {
			into = append(into, p)
		}
	}
	return into
}

// isOrTypeAlias reports whether a metaModel type alias is emitted as a named
// or-type sum declaration by parlando-gen.
func isOrTypeAlias(a *metamodel.TypeAlias) bool {
	if a.Type.Kind != metamodel.KindOr {
		return false
	}
	for i := range a.Type.Items {
		if a.Type.Items[i].IsNull() {
			return false
		}
	}
	return true
}

func enumBaseClass(e *metamodel.Enumeration) string {
	if e.Type.Kind == metamodel.KindBase {
		switch e.Type.Name {
		case metamodel.BaseURI, metamodel.BaseDocumentURI, metamodel.BaseString, metamodel.BaseRegExp:
			return "string"
		case metamodel.BaseInteger, metamodel.BaseUinteger, metamodel.BaseDecimal:
			return "number"
		case metamodel.BaseBoolean:
			return "boolean"
		case metamodel.BaseNull:
			return "null"
		}
	}
	return string(e.Type.Kind) + ":" + e.Type.Name
}

func enumExpectedGoBase(e *metamodel.Enumeration) string {
	if e.Type.Kind != metamodel.KindBase {
		return ""
	}
	switch e.Type.Name {
	case metamodel.BaseString:
		return "string"
	case metamodel.BaseInteger:
		return "int32"
	case metamodel.BaseUinteger:
		return "uint32"
	}
	return ""
}

func enumValueNames(e *metamodel.Enumeration) map[string]bool {
	names := make(map[string]bool, len(e.Values))
	for i := range e.Values {
		names[e.Values[i].Name] = true
	}
	return names
}

// declaredGoNames returns every generated top-level type name implied by the
// structures, enumerations and type aliases of m.
func declaredGoNames(m *metamodel.Model) map[string]bool {
	names := make(map[string]bool, len(m.Structures)+len(m.Enumerations)+len(m.TypeAliases))
	for i := range m.Structures {
		names[gen.Exported(m.Structures[i].Name)] = true
	}
	for i := range m.Enumerations {
		names[gen.Exported(m.Enumerations[i].Name)] = true
	}
	for i := range m.TypeAliases {
		names[gen.Exported(m.TypeAliases[i].Name)] = true
	}
	return names
}
