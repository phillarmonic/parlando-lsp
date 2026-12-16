package workspace_test

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/phillarmonic/parlando-lsp/protocol"
	"github.com/phillarmonic/parlando-lsp/protocol/lsp318"
	"github.com/phillarmonic/parlando-lsp/workspace"
)

type fakeConfigurationSource struct {
	err      error
	values   []lsp318.LSPAny
	requests [][]lsp318.ConfigurationItem
	mu       sync.Mutex
}

func (s *fakeConfigurationSource) Configuration(_ context.Context, items []lsp318.ConfigurationItem) ([]lsp318.LSPAny, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.requests = append(s.requests, append([]lsp318.ConfigurationItem(nil), items...))
	if s.err != nil {
		return nil, s.err
	}
	return append([]lsp318.LSPAny(nil), s.values...), nil
}

func (s *fakeConfigurationSource) callCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.requests)
}

func rawValue(t *testing.T, text string) lsp318.LSPAny {
	t.Helper()
	value, err := protocol.ParseRawValue([]byte(text))
	if err != nil {
		t.Fatalf("ParseRawValue(%q): %v", text, err)
	}
	return value
}

func TestConfigurationUnsupportedReturnsTypedErrorWithoutSourceCall(t *testing.T) {
	source := &fakeConfigurationSource{values: []lsp318.LSPAny{rawValue(t, `{"enabled":true}`)}}
	config := workspace.NewConfiguration(workspace.ConfigurationOptions{Source: source})
	value, err := config.Get(context.Background(), "tiny")
	if !errors.Is(err, workspace.ErrConfigurationUnsupported) {
		t.Fatalf("Get error = %v, want ErrConfigurationUnsupported", err)
	}
	var configErr *workspace.ConfigurationError
	if !errors.As(err, &configErr) || configErr.Section != "tiny" {
		t.Fatalf("Get error = %#v, want ConfigurationError naming section", err)
	}
	if !value.IsZero() {
		t.Fatalf("unsupported Get returned value %v, want zero", value)
	}
	if source.callCount() != 0 {
		t.Fatalf("source called %d times without configuration support", source.callCount())
	}
	if callErr := config.Refresh(context.Background(), "tiny"); !errors.Is(callErr, workspace.ErrConfigurationUnsupported) {
		t.Fatalf("Refresh error = %v, want ErrConfigurationUnsupported", callErr)
	}
	if callErr := config.DidChangeConfiguration(context.Background(), lsp318.DidChangeConfigurationParams{}); !errors.Is(callErr, workspace.ErrConfigurationUnsupported) {
		t.Fatalf("DidChangeConfiguration error = %v, want ErrConfigurationUnsupported", callErr)
	}
	if source.callCount() != 0 {
		t.Fatalf("source called %d times without configuration support", source.callCount())
	}
}

func TestConfigurationCachesAndRefreshesThroughSource(t *testing.T) {
	source := &fakeConfigurationSource{values: []lsp318.LSPAny{rawValue(t, `{"enabled":true}`)}}
	config := workspace.NewConfiguration(workspace.ConfigurationOptions{
		Source:    source,
		Supported: true,
	})
	config.SetClientCapabilities(lsp318.ClientCapabilities{Workspace: &lsp318.WorkspaceClientCapabilities{
		Configuration: new(true),
	}})
	if !config.Supported() {
		t.Fatal("Supported() = false after client capability")
	}

	first, err := config.Get(context.Background(), "tiny")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	second, err := config.Get(context.Background(), "tiny")
	if err != nil {
		t.Fatalf("cached Get: %v", err)
	}
	if string(first.Bytes()) != `{"enabled":true}` || string(second.Bytes()) != `{"enabled":true}` {
		t.Fatalf("values = %s and %s", first.Bytes(), second.Bytes())
	}
	if source.callCount() != 1 {
		t.Fatalf("source calls = %d, want 1 after cached Get", source.callCount())
	}
	if cached, ok := config.Cached("tiny"); !ok || string(cached.Bytes()) != `{"enabled":true}` {
		t.Fatalf("Cached = %s, %v", cached.Bytes(), ok)
	}

	source.mu.Lock()
	source.values = []lsp318.LSPAny{rawValue(t, `{"enabled":false}`)}
	source.mu.Unlock()
	if callErr := config.DidChangeConfiguration(context.Background(), lsp318.DidChangeConfigurationParams{}); callErr != nil {
		t.Fatalf("DidChangeConfiguration refresh: %v", callErr)
	}
	if source.callCount() != 2 {
		t.Fatalf("source calls = %d, want 2 after refresh", source.callCount())
	}
	refreshed, err := config.Get(context.Background(), "tiny")
	if err != nil {
		t.Fatalf("Get after refresh: %v", err)
	}
	if string(refreshed.Bytes()) != `{"enabled":false}` {
		t.Fatalf("refreshed value = %s", refreshed.Bytes())
	}
	source.mu.Lock()
	items := source.requests[len(source.requests)-1]
	source.mu.Unlock()
	if len(items) != 1 || items[0].Section == nil || *items[0].Section != "tiny" {
		t.Fatalf("refresh items = %+v, want section tiny", items)
	}
}

func TestConfigurationRefreshFailureKeepsCacheAndValidatesLength(t *testing.T) {
	source := &fakeConfigurationSource{values: []lsp318.LSPAny{rawValue(t, `{"value":1}`)}}
	config := workspace.NewConfiguration(workspace.ConfigurationOptions{Source: source, Supported: true})
	if _, callErr := config.Get(context.Background(), "a"); callErr != nil {
		t.Fatalf("Get: %v", callErr)
	}
	boom := errors.New("client unavailable")
	source.mu.Lock()
	source.err = boom
	source.mu.Unlock()
	err := config.Refresh(context.Background(), "a")
	if !errors.Is(err, boom) {
		t.Fatalf("Refresh error = %v, want source error", err)
	}
	cached, ok := config.Cached("a")
	if !ok || string(cached.Bytes()) != `{"value":1}` {
		t.Fatalf("cache changed on failed refresh: %s, %v", cached.Bytes(), ok)
	}

	source.mu.Lock()
	source.err = nil
	source.values = []lsp318.LSPAny{rawValue(t, `{"a":1}`)}
	source.mu.Unlock()
	err = config.Refresh(context.Background(), "a", "b")
	if !errors.Is(err, workspace.ErrInvalidConfiguration) {
		t.Fatalf("short response error = %v, want ErrInvalidConfiguration", err)
	}
	if _, ok := config.Cached("b"); ok {
		t.Fatal("failed refresh cached a section")
	}
}

func TestConfigurationMissingSourceAndZeroCapabilities(t *testing.T) {
	config := workspace.NewConfiguration(workspace.ConfigurationOptions{Supported: true})
	_, err := config.Get(context.Background(), "section")
	if !errors.Is(err, workspace.ErrConfigurationSourceMissing) {
		t.Fatalf("Get without source error = %v, want ErrConfigurationSourceMissing", err)
	}
	config.SetClientCapabilities(lsp318.ClientCapabilities{Workspace: &lsp318.WorkspaceClientCapabilities{
		Configuration: new(false),
	}})
	if config.Supported() {
		t.Fatal("Supported() = true for false client capability")
	}
	err = config.Refresh(context.Background())
	if !errors.Is(err, workspace.ErrConfigurationUnsupported) {
		t.Fatalf("Refresh error = %v, want ErrConfigurationUnsupported", err)
	}
}

func TestConfigurationCachesNullSection(t *testing.T) {
	source := &fakeConfigurationSource{values: []lsp318.LSPAny{rawValue(t, `null`)}}
	config := workspace.NewConfiguration(workspace.ConfigurationOptions{Source: source, Supported: true})
	value, err := config.Get(context.Background(), "nullSection")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if !value.IsNull() {
		t.Fatalf("value = %q, want JSON null", value.Bytes())
	}
	var _ workspace.ConfigurationSource = source
}
