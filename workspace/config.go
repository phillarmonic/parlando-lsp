package workspace

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"

	"github.com/phillarmonic/parlando-lsp/protocol/lsp318"
)

var (
	// ErrConfigurationUnsupported reports a configuration request when the
	// client did not advertise workspace/configuration support.
	ErrConfigurationUnsupported = errors.New("workspace: client does not support configuration")

	// ErrConfigurationSourceMissing reports a configuration request without a
	// ConfigurationSource.
	ErrConfigurationSourceMissing = errors.New("workspace: configuration source is missing")

	// ErrInvalidConfiguration reports a source response that does not match the
	// requested items.
	ErrInvalidConfiguration = errors.New("workspace: invalid configuration response")
)

// ConfigurationSource requests configuration sections from a client, normally
// through workspace/configuration. It is deliberately non-generic so the server
// can implement it with its client proxy without workspace importing server.
type ConfigurationSource interface {
	Configuration(ctx context.Context, items []lsp318.ConfigurationItem) ([]lsp318.LSPAny, error)
}

// ConfigurationOptions configures a Configuration cache.
type ConfigurationOptions struct {
	Source    ConfigurationSource
	Supported bool
}

// ConfigurationError describes a configuration failure for one section.
type ConfigurationError struct {
	Cause   error
	Section string
}

// Error returns a message naming the section or unsupported capability.
func (e *ConfigurationError) Error() string {
	if e.Cause == nil {
		return "workspace: configuration error"
	}
	if e.Section != "" {
		return fmt.Sprintf("workspace: configuration section %q: %v", e.Section, e.Cause)
	}
	return fmt.Sprintf("workspace: configuration: %v", e.Cause)
}

// Unwrap returns the sentinel or source error carried by the failure.
func (e *ConfigurationError) Unwrap() error { return e.Cause }

// Configuration caches configuration sections returned by a
// ConfigurationSource. All methods are safe for concurrent use.
type Configuration struct {
	source    ConfigurationSource
	values    map[string]lsp318.LSPAny
	requested map[string]struct{}
	sections  []string
	mu        sync.Mutex
	supported bool
}

// NewConfiguration creates a configuration cache. Supported must reflect the
// client's workspace.configuration capability; requests when it is false return
// an error matching ErrConfigurationUnsupported without calling Source.
func NewConfiguration(options ConfigurationOptions) *Configuration {
	return &Configuration{
		source:    options.Source,
		values:    make(map[string]lsp318.LSPAny),
		requested: make(map[string]struct{}),
		supported: options.Supported,
	}
}

// SetSupported updates whether the client supports configuration requests.
func (c *Configuration) SetSupported(supported bool) {
	c.mu.Lock()
	c.supported = supported
	c.mu.Unlock()
}

// SetClientCapabilities derives configuration support from client initialize
// capabilities.
func (c *Configuration) SetClientCapabilities(capabilities lsp318.ClientCapabilities) {
	c.SetSupported(capabilities.Workspace != nil &&
		capabilities.Workspace.Configuration != nil &&
		*capabilities.Workspace.Configuration)
}

// Supported reports whether the client supports workspace/configuration.
func (c *Configuration) Supported() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.supported
}

// Cached returns a cached section without contacting the source.
func (c *Configuration) Cached(section string) (lsp318.LSPAny, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	value, ok := c.values[section]
	if !ok {
		return lsp318.LSPAny{}, false
	}
	return value.Clone(), true
}

// Get returns a section from the cache, fetching it through Source when it has
// not been requested yet. An unsupported client returns ConfigurationError
// wrapping ErrConfigurationUnsupported and never calls Source.
func (c *Configuration) Get(ctx context.Context, section string) (lsp318.LSPAny, error) {
	ctx = nonNilContext(ctx)
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.supported {
		return lsp318.LSPAny{}, &ConfigurationError{Cause: ErrConfigurationUnsupported, Section: section}
	}
	if value, ok := c.values[section]; ok {
		return value.Clone(), nil
	}
	if c.source == nil {
		return lsp318.LSPAny{}, &ConfigurationError{Cause: ErrConfigurationSourceMissing, Section: section}
	}
	c.trackLocked(section)
	values, err := c.source.Configuration(ctx, []lsp318.ConfigurationItem{{Section: new(section)}})
	if err != nil {
		return lsp318.LSPAny{}, &ConfigurationError{Cause: err, Section: section}
	}
	if len(values) != 1 {
		return lsp318.LSPAny{}, &ConfigurationError{
			Cause:   fmt.Errorf("%w: requested 1 section, got %d", ErrInvalidConfiguration, len(values)),
			Section: section,
		}
	}
	value := values[0].Clone()
	c.values[section] = value
	return value.Clone(), nil
}

// Refresh re-fetches the given sections, or every previously requested section
// when none are named. The cache changes only when the whole request succeeds.
func (c *Configuration) Refresh(ctx context.Context, sections ...string) error {
	ctx = nonNilContext(ctx)
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.supported {
		return &ConfigurationError{Cause: ErrConfigurationUnsupported}
	}
	if c.source == nil {
		return &ConfigurationError{Cause: ErrConfigurationSourceMissing}
	}
	targets := slices.Clone(sections)
	if len(targets) == 0 {
		targets = slices.Clone(c.sections)
	}
	if len(targets) == 0 {
		return nil
	}
	targets = uniqueStrings(targets)
	items := make([]lsp318.ConfigurationItem, len(targets))
	for i, section := range targets {
		items[i] = lsp318.ConfigurationItem{Section: new(section)}
	}
	values, err := c.source.Configuration(ctx, items)
	if err != nil {
		return &ConfigurationError{Cause: err}
	}
	if len(values) != len(targets) {
		return &ConfigurationError{
			Cause: fmt.Errorf("%w: requested %d sections, got %d", ErrInvalidConfiguration, len(targets), len(values)),
		}
	}
	for i, section := range targets {
		c.trackLocked(section)
		c.values[section] = values[i].Clone()
	}
	return nil
}

// DidChangeConfiguration refreshes every previously requested section through
// ConfigurationSource. The incoming settings are not treated as a substitute
// for workspace/configuration support.
func (c *Configuration) DidChangeConfiguration(ctx context.Context, _ lsp318.DidChangeConfigurationParams) error {
	return c.Refresh(ctx)
}

func (c *Configuration) trackLocked(section string) {
	if _, ok := c.requested[section]; ok {
		return
	}
	c.requested[section] = struct{}{}
	c.sections = append(c.sections, section)
}

func uniqueStrings(values []string) []string {
	result := make([]string, 0, len(values))
	seen := make(map[string]struct{}, len(values))
	for _, value := range values {
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		result = append(result, value)
	}
	return result
}

func nonNilContext(ctx context.Context) context.Context {
	if ctx == nil {
		return context.Background()
	}
	return ctx
}
