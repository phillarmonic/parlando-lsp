package gen

import (
	"fmt"
	"strings"

	"github.com/phillarmonic/parlando-lsp/internal/metamodel"
)

// capabilityEntry is one reviewed server-capability decision for a
// client-to-server method that the metaModel leaves without serverCapability.
// Exactly one of ServerCapability, RuntimeOwned or DynamicRegistrationOnly is
// set for each entry.
type capabilityEntry struct {
	ServerCapability        string
	Rationale               string
	RuntimeOwned            bool
	DynamicRegistrationOnly bool
}

// reviewedCapabilities is the reviewed table for the 14 client-to-server
// LSP 3.18 methods the metaModel declares without
// serverCapability. Shared parent capabilities use the parent's capability
// path; lifecycle, progress-cancel and $/ methods belong to the runtime;
// workspace configuration and watched-file notifications have no static server
// capability and are dynamic-registration only.
var reviewedCapabilities = map[string]capabilityEntry{
	"typeHierarchy/supertypes": {
		ServerCapability: "typeHierarchyProvider",
		Rationale:        "shares typeHierarchyProvider with textDocument/prepareTypeHierarchy",
	},
	"typeHierarchy/subtypes": {
		ServerCapability: "typeHierarchyProvider",
		Rationale:        "shares typeHierarchyProvider with textDocument/prepareTypeHierarchy",
	},
	"notebookDocument/didOpen": {
		ServerCapability: "notebookDocumentSync",
		Rationale:        "notebook synchronization is advertised under notebookDocumentSync",
	},
	"notebookDocument/didChange": {
		ServerCapability: "notebookDocumentSync",
		Rationale:        "notebook synchronization is advertised under notebookDocumentSync",
	},
	"notebookDocument/didSave": {
		ServerCapability: "notebookDocumentSync",
		Rationale:        "notebook synchronization is advertised under notebookDocumentSync",
	},
	"notebookDocument/didClose": {
		ServerCapability: "notebookDocumentSync",
		Rationale:        "notebook synchronization is advertised under notebookDocumentSync",
	},
	"initialize": {
		RuntimeOwned: true,
		Rationale:    "lifecycle request handled by the protocol runtime",
	},
	"initialized": {
		RuntimeOwned: true,
		Rationale:    "lifecycle notification handled by the protocol runtime",
	},
	"shutdown": {
		RuntimeOwned: true,
		Rationale:    "lifecycle request handled by the protocol runtime",
	},
	"exit": {
		RuntimeOwned: true,
		Rationale:    "lifecycle notification handled by the protocol runtime",
	},
	"window/workDoneProgress/cancel": {
		RuntimeOwned: true,
		Rationale:    "work-done progress cancellation belongs to the protocol runtime",
	},
	"$/setTrace": {
		RuntimeOwned: true,
		Rationale:    "$/ methods belong to the protocol runtime",
	},
	"workspace/didChangeConfiguration": {
		DynamicRegistrationOnly: true,
		Rationale:               "no static server capability; dynamic registration only",
	},
	"workspace/didChangeWatchedFiles": {
		DynamicRegistrationOnly: true,
		Rationale:               "no static server capability; dynamic registration only",
	},
}

type resolvedCapability struct {
	serverCapability        string
	runtimeOwned            bool
	dynamicRegistrationOnly bool
}

func modelHasCapabilityMetadata(m *metamodel.Model) bool {
	for i := range m.Requests {
		r := &m.Requests[i]
		if r.ServerCapability != "" || r.ClientCapability != "" {
			return true
		}
	}
	for i := range m.Notifications {
		n := &m.Notifications[i]
		if n.ServerCapability != "" || n.ClientCapability != "" {
			return true
		}
	}
	return false
}

func validateCapabilityTable() error {
	for method, entry := range reviewedCapabilities {
		if err := validateCapabilityEntry(method, entry); err != nil {
			return err
		}
	}
	return nil
}

func validateCapabilityEntry(method string, entry capabilityEntry) error {
	kinds := 0
	if entry.ServerCapability != "" {
		kinds++
	}
	if entry.RuntimeOwned {
		kinds++
	}
	if entry.DynamicRegistrationOnly {
		kinds++
	}
	if kinds != 1 {
		return fmt.Errorf("capability table entry %s must set exactly one of ServerCapability, RuntimeOwned or DynamicRegistrationOnly", method)
	}
	if strings.TrimSpace(entry.Rationale) == "" {
		return fmt.Errorf("capability table entry %s must record a rationale", method)
	}
	return nil
}

// resolveServerCapability resolves one method's server-side capability metadata.
// Capability-bearing models must supply a capability path or a reviewed table
// entry for every client-to-server method; capability-free models (LSP 3.17)
// remain faithful to their metaModel and leave it empty.
func (g *generator) resolveServerCapability(method, fromModel string, direction metamodel.Direction) (resolvedCapability, error) {
	if fromModel != "" {
		if _, ok := reviewedCapabilities[method]; ok {
			return resolvedCapability{}, fmt.Errorf("reviewed capability table entry for %s is stale: metaModel declares serverCapability %q", method, fromModel)
		}
		return resolvedCapability{serverCapability: fromModel}, nil
	}
	if !g.capabilityMetadata || direction != metamodel.ClientToServer {
		return resolvedCapability{}, nil
	}
	entry, ok := reviewedCapabilities[method]
	if !ok {
		return resolvedCapability{}, fmt.Errorf("client-to-server method %s has no serverCapability and no reviewed capability table entry", method)
	}
	if err := validateCapabilityEntry(method, entry); err != nil {
		return resolvedCapability{}, err
	}
	return resolvedCapability{
		serverCapability:        entry.ServerCapability,
		runtimeOwned:            entry.RuntimeOwned,
		dynamicRegistrationOnly: entry.DynamicRegistrationOnly,
	}, nil
}
