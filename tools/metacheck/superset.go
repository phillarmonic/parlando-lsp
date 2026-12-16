package main

import (
	"fmt"
	"maps"

	"github.com/phillarmonic/parlando-lsp/internal/metamodel"
)

// checkSuperset enforces the 3.18 superset rule over the two metaModels: the
// newer model must not remove a declaration, remove or narrow a property, or make an
// optional property required. Property type narrowing, widened union arms and
// wire-shape changes are checked structurally by gen.VersionDeltaKeys, whose
// error is reported alongside these declaration-level findings.
func checkSuperset(oldModel, newModel *metamodel.Model, oldIdx, newIdx *modelIndex, findings *[]string) {
	add := func(format string, args ...any) {
		*findings = append(*findings, fmt.Sprintf("%s: %s", metamodel.V318, fmt.Sprintf(format, args...)))
	}

	for i := range oldModel.Structures {
		oldS := &oldModel.Structures[i]
		newS := newIdx.structures[oldS.Name]
		if newS == nil {
			add("structure %s was removed from the %s superset", oldS.Name, metamodel.V317)
			continue
		}
		oldProps, oldErr := oldIdx.flattened(oldS.Name)
		newProps, newErr := newIdx.flattened(newS.Name)
		if oldErr != nil {
			add("structure %s in %s: %v", oldS.Name, metamodel.V317, oldErr)
			continue
		}
		if newErr != nil {
			add("structure %s in %s: %v", oldS.Name, metamodel.V318, newErr)
			continue
		}
		oldByName := make(map[string]metamodel.Property, len(oldProps))
		for j := range oldProps {
			oldByName[oldProps[j].Name] = oldProps[j]
		}
		newByName := make(map[string]metamodel.Property, len(newProps))
		for j := range newProps {
			newByName[newProps[j].Name] = newProps[j]
		}
		for j := range oldProps {
			oldProp := &oldProps[j]
			newProp, ok := newByName[oldProp.Name]
			if !ok {
				add("structure %s property %s was removed from the %s superset", oldS.Name, oldProp.Name, metamodel.V317)
				continue
			}
			if oldProp.Optional && !newProp.Optional {
				add("structure %s property %s was made required (optional in %s)", oldS.Name, oldProp.Name, metamodel.V317)
			}
		}
		for j := range newProps {
			newProp := &newProps[j]
			if _, ok := oldByName[newProp.Name]; !ok && !newProp.Optional {
				add("structure %s adds required property %s", oldS.Name, newProp.Name)
			}
		}
	}

	for i := range oldModel.Enumerations {
		oldE := &oldModel.Enumerations[i]
		newE := newIdx.enums[oldE.Name]
		if newE != nil {
			if enumBaseClass(oldE) != enumBaseClass(newE) {
				add("enumeration %s changes base type from %s to %s", oldE.Name, enumBaseClass(oldE), enumBaseClass(newE))
			}
			newNames := enumValueNames(newE)
			for j := range oldE.Values {
				oldValue := &oldE.Values[j]
				if !newNames[oldValue.Name] {
					add("enumeration %s removes value %s", oldE.Name, oldValue.Name)
				}
			}
			continue
		}
		if !hasEquivalentEnumRename(newModel, oldE) {
			add("enumeration %s was removed from the %s superset", oldE.Name, metamodel.V317)
		}
	}

	for i := range oldModel.TypeAliases {
		oldA := &oldModel.TypeAliases[i]
		if newIdx.aliases[oldA.Name] == nil {
			add("type alias %s was removed from the %s superset", oldA.Name, metamodel.V317)
		}
	}

	newRequests := make(map[string]bool, len(newModel.Requests))
	for i := range newModel.Requests {
		newRequests[newModel.Requests[i].Method] = true
	}
	for i := range oldModel.Requests {
		method := oldModel.Requests[i].Method
		if !newRequests[method] {
			add("request %s was removed from the %s superset", method, metamodel.V317)
		}
	}

	newNotifications := make(map[string]bool, len(newModel.Notifications))
	for i := range newModel.Notifications {
		newNotifications[newModel.Notifications[i].Method] = true
	}
	for i := range oldModel.Notifications {
		method := oldModel.Notifications[i].Method
		if !newNotifications[method] {
			add("notification %s was removed from the %s superset", method, metamodel.V317)
		}
	}
}

// hasEquivalentEnumRename reports whether a removed 3.17 enumeration reappears
// under a new name in 3.18 with the same base wire type and value set, as
// TraceValues -> TraceValue does.
func hasEquivalentEnumRename(newModel *metamodel.Model, oldE *metamodel.Enumeration) bool {
	oldNames := enumValueNames(oldE)
	for i := range newModel.Enumerations {
		candidate := &newModel.Enumerations[i]
		if candidate.Name == oldE.Name {
			continue
		}
		if enumBaseClass(candidate) != enumBaseClass(oldE) {
			continue
		}
		if maps.Equal(enumValueNames(candidate), oldNames) {
			return true
		}
	}
	return false
}
