// Package workspace tracks workspace folders, configuration sections, file
// overlays and atomic WorkspaceEdit application.
package workspace

import (
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"slices"
	"sync"

	"github.com/phillarmonic/parlando-lsp/document"
	"github.com/phillarmonic/parlando-lsp/protocol/lsp318"
)

var (
	// ErrWorkspaceFoldersUnsupported reports a workspace folder change for a
	// client that did not advertise workspace folder support.
	ErrWorkspaceFoldersUnsupported = errors.New("workspace: client does not support workspace folders")

	// ErrInvalidWorkspaceFolder reports a workspace folder with an invalid URI.
	ErrInvalidWorkspaceFolder = errors.New("workspace: invalid workspace folder")
)

// Workspace tracks the folders of one workspace session. Initialize records
// the initial folders from initialize parameters and DidChangeWorkspaceFolders
// applies accepted folder events. All methods are safe for concurrent use.
type Workspace struct {
	folders          []lsp318.WorkspaceFolder
	mu               sync.RWMutex
	foldersSupported bool
}

// NewWorkspace creates an empty Workspace.
func NewWorkspace() *Workspace {
	return &Workspace{}
}

// Initialize records the workspace folders from initialize params. When the
// client supports workspace folders and supplies them, the list is used after
// collapsing duplicate normalized URIs in first-seen order. Otherwise a single
// folder is derived from rootUri, or rootPath when rootUri is absent.
func (w *Workspace) Initialize(params lsp318.InitializeParams) error {
	supported := params.Capabilities.Workspace != nil &&
		params.Capabilities.Workspace.WorkspaceFolders != nil &&
		*params.Capabilities.Workspace.WorkspaceFolders

	var initial []lsp318.WorkspaceFolder
	if supported {
		if folders, ok := params.WorkspaceFolders.Get(); ok {
			initial = folders
		}
	}
	if len(initial) == 0 && !supported {
		folder, ok, err := rootFolder(params)
		if err != nil {
			return err
		}
		if ok {
			initial = []lsp318.WorkspaceFolder{folder}
		}
	}
	if len(initial) == 0 && supported {
		if _, ok := params.WorkspaceFolders.Get(); !ok {
			folder, hasFolder, err := rootFolder(params)
			if err != nil {
				return err
			}
			if hasFolder {
				initial = []lsp318.WorkspaceFolder{folder}
			}
		}
	}

	normalized, err := normalizeFolders(initial)
	if err != nil {
		return err
	}
	w.mu.Lock()
	w.folders = normalized
	w.foldersSupported = supported
	w.mu.Unlock()
	return nil
}

// DidChangeWorkspaceFolders applies an added/removed folder event when the
// client advertised workspace folder support. Removed URIs are dropped first,
// then added URIs are appended, collapsing duplicates and preserving order.
func (w *Workspace) DidChangeWorkspaceFolders(params lsp318.DidChangeWorkspaceFoldersParams) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.foldersSupported {
		return ErrWorkspaceFoldersUnsupported
	}
	removed, err := normalizeFolders(params.Event.Removed)
	if err != nil {
		return err
	}
	added, err := normalizeFolders(params.Event.Added)
	if err != nil {
		return err
	}

	removeSet := make(map[string]struct{}, len(removed))
	for _, folder := range removed {
		removeSet[folder.URI] = struct{}{}
	}
	next := make([]lsp318.WorkspaceFolder, 0, len(w.folders)+len(added))
	seen := make(map[string]struct{}, len(w.folders)+len(added))
	for _, folder := range w.folders {
		if _, drop := removeSet[folder.URI]; drop {
			continue
		}
		if _, duplicate := seen[folder.URI]; duplicate {
			continue
		}
		seen[folder.URI] = struct{}{}
		next = append(next, folder)
	}
	for _, folder := range added {
		if _, duplicate := seen[folder.URI]; duplicate {
			continue
		}
		seen[folder.URI] = struct{}{}
		next = append(next, folder)
	}
	w.folders = next
	return nil
}

// Folders returns an immutable copy of the current workspace folders.
func (w *Workspace) Folders() []lsp318.WorkspaceFolder {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return slices.Clone(w.folders)
}

// SupportsWorkspaceFolders reports whether the initialized client advertised
// workspace folder support.
func (w *Workspace) SupportsWorkspaceFolders() bool {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.foldersSupported
}

func normalizeFolders(folders []lsp318.WorkspaceFolder) ([]lsp318.WorkspaceFolder, error) {
	if len(folders) == 0 {
		return []lsp318.WorkspaceFolder{}, nil
	}
	normalized := make([]lsp318.WorkspaceFolder, 0, len(folders))
	seen := make(map[string]struct{}, len(folders))
	for _, folder := range folders {
		uri, err := document.ParseURI(folder.URI)
		if err != nil {
			return nil, fmt.Errorf("%w: %q: %w", ErrInvalidWorkspaceFolder, folder.URI, err)
		}
		key := uri.String()
		if _, duplicate := seen[key]; duplicate {
			continue
		}
		seen[key] = struct{}{}
		folder.URI = key
		normalized = append(normalized, folder)
	}
	return normalized, nil
}

func rootFolder(params lsp318.InitializeParams) (lsp318.WorkspaceFolder, bool, error) {
	if rootURI, ok := params.RootURI.Get(); ok && rootURI != "" { //nolint:staticcheck // supports the rootUri fallback.
		uri, err := document.ParseURI(rootURI)
		if err != nil {
			return lsp318.WorkspaceFolder{}, false, fmt.Errorf("%w: rootUri %q: %w", ErrInvalidWorkspaceFolder, rootURI, err)
		}
		return lsp318.WorkspaceFolder{URI: uri.String(), Name: folderName(uri)}, true, nil
	}
	if rootPath, ok := params.RootPath.Get(); ok && rootPath != "" { //nolint:staticcheck // supports the rootPath fallback.
		absolute, err := filepath.Abs(rootPath)
		if err != nil {
			return lsp318.WorkspaceFolder{}, false, fmt.Errorf("%w: rootPath %q: %w", ErrInvalidWorkspaceFolder, rootPath, err)
		}
		parsed, err := document.ParseURI(fileURIFromPath(absolute))
		if err != nil {
			return lsp318.WorkspaceFolder{}, false, fmt.Errorf("%w: rootPath %q: %w", ErrInvalidWorkspaceFolder, rootPath, err)
		}
		return lsp318.WorkspaceFolder{URI: parsed.String(), Name: folderName(parsed)}, true, nil
	}
	return lsp318.WorkspaceFolder{}, false, nil
}

func folderName(uri document.URI) string {
	cleaned := uri.Path()
	base := path.Base(cleaned)
	if base == "." || base == "/" || base == "" {
		if cleaned == "" {
			return uri.String()
		}
		return cleaned
	}
	return base
}
