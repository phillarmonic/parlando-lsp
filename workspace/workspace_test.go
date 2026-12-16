package workspace_test

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/phillarmonic/parlando-lsp/protocol"
	"github.com/phillarmonic/parlando-lsp/protocol/lsp318"
	"github.com/phillarmonic/parlando-lsp/workspace"
)

func folderSupport() lsp318.ClientCapabilities {
	return lsp318.ClientCapabilities{Workspace: &lsp318.WorkspaceClientCapabilities{
		WorkspaceFolders: new(true),
	}}
}

func TestWorkspaceInitializeFoldersDeduplicatesAndNormalizes(t *testing.T) {
	ws := workspace.NewWorkspace()
	err := ws.Initialize(lsp318.InitializeParams{
		Capabilities: folderSupport(),
		RootURI:      protocol.NullOf[string](), //nolint:staticcheck // rootUri fallback is supported.
		WorkspaceFolders: protocol.Some([]lsp318.WorkspaceFolder{
			{URI: "file:///root/one", Name: "one"},
			{URI: "file:///root/%62", Name: "bee"},
			{URI: "file:///root/o%6ee", Name: "duplicate"},
			{URI: "file:///root/b", Name: "second-b"},
		}),
	})
	if err != nil {
		t.Fatalf("Initialize: %v", err)
	}
	folders := ws.Folders()
	if len(folders) != 2 {
		t.Fatalf("len(Folders()) = %d, want 2: %+v", len(folders), folders)
	}
	if folders[0].URI != "file:///root/one" || folders[0].Name != "one" {
		t.Fatalf("folders[0] = %+v", folders[0])
	}
	if folders[1].URI != "file:///root/b" || folders[1].Name != "bee" {
		t.Fatalf("folders[1] = %+v", folders[1])
	}
	if !ws.SupportsWorkspaceFolders() {
		t.Fatal("SupportsWorkspaceFolders() = false, want true")
	}

	folders[0].Name = "mutated"
	if ws.Folders()[0].Name != "one" {
		t.Fatal("Folders returned mutable backing storage")
	}
}

func TestWorkspaceInitializeRootFallbacks(t *testing.T) {
	t.Run("rootUri", func(t *testing.T) {
		ws := workspace.NewWorkspace()
		err := ws.Initialize(lsp318.InitializeParams{
			Capabilities: lsp318.ClientCapabilities{},
			RootURI:      protocol.Some("file:///workspace/project/"), //nolint:staticcheck // rootUri fallback is supported.
		})
		if err != nil {
			t.Fatalf("Initialize: %v", err)
		}
		folders := ws.Folders()
		if len(folders) != 1 || folders[0].URI != "file:///workspace/project/" || folders[0].Name != "project" {
			t.Fatalf("Folders = %+v", folders)
		}
		if ws.SupportsWorkspaceFolders() {
			t.Fatal("SupportsWorkspaceFolders() = true without capability")
		}
	})

	t.Run("rootPath", func(t *testing.T) {
		dir := t.TempDir()
		ws := workspace.NewWorkspace()
		err := ws.Initialize(lsp318.InitializeParams{
			Capabilities: lsp318.ClientCapabilities{},
			RootURI:      protocol.NullOf[string](), //nolint:staticcheck // rootUri fallback is supported.
			RootPath:     protocol.Some(dir),        //nolint:staticcheck // rootPath fallback is supported.
		})
		if err != nil {
			t.Fatalf("Initialize: %v", err)
		}
		folders := ws.Folders()
		if len(folders) != 1 || folders[0].Name != filepath.Base(dir) {
			t.Fatalf("Folders = %+v", folders)
		}
		wantURI := fileURI(dir)
		if folders[0].URI != wantURI {
			t.Fatalf("folder URI = %q, want %q", folders[0].URI, wantURI)
		}
	})

	t.Run("invalid rootUri", func(t *testing.T) {
		ws := workspace.NewWorkspace()
		err := ws.Initialize(lsp318.InitializeParams{
			Capabilities: lsp318.ClientCapabilities{},
			RootURI:      protocol.Some("not a uri"), //nolint:staticcheck // rootUri escape fallback is supported.
		})
		if !errors.Is(err, workspace.ErrInvalidWorkspaceFolder) {
			t.Fatalf("Initialize error = %v, want ErrInvalidWorkspaceFolder", err)
		}
	})
}

func TestWorkspaceDidChangeFoldersRequiresSupportAndPreservesOrder(t *testing.T) {
	unsupported := workspace.NewWorkspace()
	if callErr := unsupported.Initialize(lsp318.InitializeParams{Capabilities: lsp318.ClientCapabilities{}}); callErr != nil {
		t.Fatalf("Initialize: %v", callErr)
	}
	err := unsupported.DidChangeWorkspaceFolders(lsp318.DidChangeWorkspaceFoldersParams{
		Event: lsp318.WorkspaceFoldersChangeEvent{
			Added: []lsp318.WorkspaceFolder{{URI: "file:///a", Name: "a"}},
		},
	})
	if !errors.Is(err, workspace.ErrWorkspaceFoldersUnsupported) {
		t.Fatalf("DidChangeWorkspaceFolders error = %v, want ErrWorkspaceFoldersUnsupported", err)
	}

	ws := workspace.NewWorkspace()
	if callErr := ws.Initialize(lsp318.InitializeParams{
		Capabilities:     folderSupport(),
		RootURI:          protocol.NullOf[string](), //nolint:staticcheck // rootUri fallback is supported.
		WorkspaceFolders: protocol.Some([]lsp318.WorkspaceFolder{{URI: "file:///a", Name: "a"}}),
	}); callErr != nil {
		t.Fatalf("Initialize: %v", callErr)
	}
	err = ws.DidChangeWorkspaceFolders(lsp318.DidChangeWorkspaceFoldersParams{
		Event: lsp318.WorkspaceFoldersChangeEvent{
			Removed: []lsp318.WorkspaceFolder{{URI: "file:///a", Name: "old"}},
			Added: []lsp318.WorkspaceFolder{
				{URI: "file:///b", Name: "b"},
				{URI: "file:///b", Name: "b-duplicate"},
				{URI: "file:///c", Name: "c"},
			},
		},
	})
	if err != nil {
		t.Fatalf("DidChangeWorkspaceFolders: %v", err)
	}
	folders := ws.Folders()
	if len(folders) != 2 || folders[0].URI != "file:///b" || folders[1].URI != "file:///c" {
		t.Fatalf("Folders = %+v", folders)
	}
	if callErr := ws.DidChangeWorkspaceFolders(lsp318.DidChangeWorkspaceFoldersParams{
		Event: lsp318.WorkspaceFoldersChangeEvent{Added: []lsp318.WorkspaceFolder{{URI: "bad", Name: "bad"}}},
	}); !errors.Is(callErr, workspace.ErrInvalidWorkspaceFolder) {
		t.Fatalf("invalid folder error = %v, want ErrInvalidWorkspaceFolder", callErr)
	}
	if len(ws.Folders()) != 2 {
		t.Fatal("failed folder event mutated folders")
	}
}
