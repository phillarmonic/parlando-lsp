package workspace_test

import (
	"context"
	"errors"
	"net/url"
	"os"
	"os/user"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/phillarmonic/parlando-lsp/document"
	"github.com/phillarmonic/parlando-lsp/protocol/lsp318"
	"github.com/phillarmonic/parlando-lsp/workspace"
)

func fileURI(path string) string {
	slash := filepath.ToSlash(path)
	if !strings.HasPrefix(slash, "/") {
		slash = "/" + slash
	}
	return (&url.URL{Scheme: "file", Path: slash}).String()
}

func TestOSLoaderReadsPercentDecodedPathWithinRoot(t *testing.T) {
	root := t.TempDir()
	fileName := "hello world-é.txt"
	path := filepath.Join(root, fileName)
	if callErr := os.WriteFile(path, []byte("content"), 0o600); callErr != nil {
		t.Fatalf("WriteFile: %v", callErr)
	}
	loader, err := workspace.NewOSLoader(workspace.OSLoaderOptions{Roots: []string{root}})
	if err != nil {
		t.Fatalf("NewOSLoader: %v", err)
	}
	uri := fileURI(path)
	data, err := loader.Load(context.Background(), uri)
	if err != nil {
		t.Fatalf("Load(%q): %v", uri, err)
	}
	if string(data) != "content" {
		t.Fatalf("data = %q, want content", data)
	}
}

func TestOSLoaderRejectsOutOfRootAndTypedErrors(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "root")
	outside := filepath.Join(base, "outside.txt")
	if callErr := os.MkdirAll(root, 0o755); callErr != nil {
		t.Fatalf("MkdirAll: %v", callErr)
	}
	if callErr := os.WriteFile(outside, []byte("secret"), 0o600); callErr != nil {
		t.Fatalf("WriteFile outside: %v", callErr)
	}
	loader, err := workspace.NewOSLoader(workspace.OSLoaderOptions{Roots: []string{fileURI(root)}})
	if err != nil {
		t.Fatalf("NewOSLoader: %v", err)
	}
	for _, uri := range []string{
		fileURI(outside),
		fileURI(filepath.Join(root, "..", "outside.txt")),
		fileURI(root) + "/%2e%2e/outside.txt",
	} {
		_, loadErr := loader.Load(context.Background(), uri)
		if !errors.Is(loadErr, workspace.ErrOutsideRoot) {
			t.Fatalf("Load(%q) error = %v, want ErrOutsideRoot", uri, loadErr)
		}
		var fileErr *workspace.FileError
		if !errors.As(loadErr, &fileErr) || fileErr.URI == "" || !strings.Contains(fileErr.Error(), fileErr.URI) {
			t.Fatalf("Load(%q) error = %#v, want FileError naming URI", uri, loadErr)
		}
	}

	_, loadErr := loader.Load(context.Background(), fileURI(filepath.Join(root, "missing.txt")))
	if !errors.Is(loadErr, workspace.ErrFileNotFound) {
		t.Fatalf("missing error = %v, want ErrFileNotFound", loadErr)
	}
	_, loadErr = loader.Load(context.Background(), "https://example.com/file.txt")
	if !errors.Is(loadErr, workspace.ErrUnsupportedScheme) {
		t.Fatalf("scheme error = %v, want ErrUnsupportedScheme", loadErr)
	}

	allowed, err := workspace.NewOSLoader(workspace.OSLoaderOptions{AllowOutsideRoot: true})
	if err != nil {
		t.Fatalf("NewOSLoader allow: %v", err)
	}
	data, err := allowed.Load(context.Background(), fileURI(outside))
	if err != nil || string(data) != "secret" {
		t.Fatalf("allowed Load = %q, %v", data, err)
	}
}

func TestOSLoaderPermissionError(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows file modes do not deny read access")
	}
	if current, err := user.Current(); err == nil && current.Uid == "0" {
		t.Skip("root can read mode 000 files")
	}
	root := t.TempDir()
	path := filepath.Join(root, "secret.txt")
	if callErr := os.WriteFile(path, []byte("hidden"), 0o600); callErr != nil {
		t.Fatalf("WriteFile: %v", callErr)
	}
	if callErr := os.Chmod(path, 0); callErr != nil {
		t.Fatalf("Chmod: %v", callErr)
	}
	t.Cleanup(func() { _ = os.Chmod(path, 0o600) })
	loader, err := workspace.NewOSLoader(workspace.OSLoaderOptions{Roots: []string{root}})
	if err != nil {
		t.Fatalf("NewOSLoader: %v", err)
	}
	_, err = loader.Load(context.Background(), fileURI(path))
	if !errors.Is(err, workspace.ErrFilePermission) {
		t.Fatalf("Load error = %v, want ErrFilePermission", err)
	}
}

func TestOverlayPrefersOpenSnapshotThenLoader(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "main.tiny")
	if callErr := os.WriteFile(path, []byte("disk text"), 0o600); callErr != nil {
		t.Fatalf("WriteFile: %v", callErr)
	}
	loader, err := workspace.NewOSLoader(workspace.OSLoaderOptions{Roots: []string{root}})
	if err != nil {
		t.Fatalf("NewOSLoader: %v", err)
	}
	store, err := document.NewStore(document.StoreOptions{Encoding: lsp318.PositionEncodingKindUTF8})
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	uri := fileURI(path)
	if callErr := store.DidOpen(lsp318.DidOpenTextDocumentParams{TextDocument: lsp318.TextDocumentItem{
		URI: uri, LanguageID: "tiny", Version: 7, Text: "open text",
	}}); callErr != nil {
		t.Fatalf("DidOpen: %v", callErr)
	}
	overlay, err := workspace.NewOverlay(workspace.OverlayOptions{Documents: store, Loader: loader})
	if err != nil {
		t.Fatalf("NewOverlay: %v", err)
	}
	if overlay.Encoding() != lsp318.PositionEncodingKindUTF8 {
		t.Fatalf("Encoding = %q, want utf-8 inherited from store", overlay.Encoding())
	}
	open, err := overlay.Read(context.Background(), uri)
	if err != nil {
		t.Fatalf("Read open: %v", err)
	}
	if open.Version() != 7 || open.Text() != "open text" {
		t.Fatalf("open snapshot = version %d text %q", open.Version(), open.Text())
	}
	if callErr := store.DidClose(lsp318.DidCloseTextDocumentParams{TextDocument: lsp318.TextDocumentIdentifier{URI: uri}}); callErr != nil {
		t.Fatalf("DidClose: %v", callErr)
	}
	disk, err := overlay.Read(context.Background(), uri)
	if err != nil {
		t.Fatalf("Read disk: %v", err)
	}
	if disk.Version() != 0 || disk.Text() != "disk text" || disk.Encoding() != lsp318.PositionEncodingKindUTF8 {
		t.Fatalf("disk snapshot = version %d text %q encoding %q", disk.Version(), disk.Text(), disk.Encoding())
	}

	_, err = overlay.Read(context.Background(), fileURI(filepath.Join(root, "missing.tiny")))
	if !errors.Is(err, workspace.ErrFileNotFound) {
		t.Fatalf("missing Read error = %v, want ErrFileNotFound", err)
	}
	var fileErr *workspace.FileError
	if !errors.As(err, &fileErr) || fileErr.URI == "" {
		t.Fatalf("missing Read error = %#v, want FileError with URI", err)
	}
}

func TestOverlayErrorsForMissingLoaderAndInvalidEncoding(t *testing.T) {
	overlay, err := workspace.NewOverlay(workspace.OverlayOptions{})
	if err != nil {
		t.Fatalf("NewOverlay: %v", err)
	}
	_, err = overlay.Read(context.Background(), "file:///a.txt")
	if !errors.Is(err, workspace.ErrNoLoader) {
		t.Fatalf("Read without loader error = %v, want ErrNoLoader", err)
	}
	if _, callErr := workspace.NewOverlay(workspace.OverlayOptions{Encoding: "utf-7"}); !errors.Is(callErr, document.ErrInvalidEncoding) {
		t.Fatalf("NewOverlay invalid encoding error = %v, want ErrInvalidEncoding", callErr)
	}
}
