package gen

import (
	"slices"

	"github.com/phillarmonic/parlando-lsp/internal/metamodel"
)

// Exported returns the exported Go identifier parlando-gen uses for a
// metaModel declaration name.
func Exported(name string) string { return exported(name) }

// VersionDeltaKeys derives the structural version delta between oldM and newM
// and returns its member keys sorted. It applies the same structural superset
// checks as generation but does not require a reviewed gating decision; it
// exists so tools/metacheck can inspect the delta table and gating coverage.
func VersionDeltaKeys(oldM, newM *metamodel.Model) ([]string, error) {
	entries, err := deriveDelta(oldM, newM)
	if err != nil {
		return nil, err
	}
	keys := make([]string, len(entries))
	for i := range entries {
		keys[i] = entries[i].Key
	}
	slices.Sort(keys)
	return keys, nil
}

// GatingDecision is the reviewed compatible-profile decision for one delta
// entry. Exactly one of ClientCapability or Ungated is set, and Rationale
// records why the table chose it.
type GatingDecision struct {
	ClientCapability string
	Rationale        string
	Ungated          bool
}

// ReviewedGating returns a copy of the reviewed gating table keyed by delta
// entry. Callers receive their own map and cannot mutate the generator table.
func ReviewedGating() map[string]GatingDecision {
	out := make(map[string]GatingDecision, len(reviewedGating))
	for key, entry := range reviewedGating {
		out[key] = GatingDecision(entry)
	}
	return out
}
