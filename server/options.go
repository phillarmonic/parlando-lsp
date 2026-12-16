package server

import (
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"strings"
	"time"

	"github.com/phillarmonic/parlando-lsp/internal/version"
	"github.com/phillarmonic/parlando-lsp/protocol"
)

var (
	// ErrInvalidOptions reports an Options value that New rejected.
	ErrInvalidOptions = errors.New("server: invalid options")
	// ErrServerStarted reports a handler registration attempted after Serve
	// began using the server.
	ErrServerStarted = errors.New("server: registration after Serve started")
	// ErrDuplicateMethod reports two handlers registered for one method.
	ErrDuplicateMethod = errors.New("server: duplicate method registration")
	// ErrRuntimeMethod reports a handler registration for a lifecycle or $/
	// method owned by the server runtime.
	ErrRuntimeMethod = errors.New("server: runtime-owned method cannot be registered")
	// ErrInvalidMethod reports an empty or malformed method name.
	ErrInvalidMethod = errors.New("server: invalid method")
	// ErrNilHandler reports a nil handler passed to a registration method.
	ErrNilHandler = errors.New("server: nil handler")
	// ErrInvalidDirection reports a handler registered for a server-to-client
	// method.
	ErrInvalidDirection = errors.New("server: invalid handler direction")
	// ErrInvalidConnection reports a nil or unsupported Serve connection.
	ErrInvalidConnection = errors.New("server: invalid connection")
	// ErrExitWithoutShutdown is returned by Serve when the session exited
	// without a preceding shutdown request or closed the stream first.
	ErrExitWithoutShutdown = errors.New("server: exit without shutdown")
	// ErrInvalidCapability reports a capability path, option value or derived
	// capability set that the active protocol profile cannot express.
	ErrInvalidCapability = errors.New("server: invalid capability")
	// ErrCapabilityUnsupported reports a handler whose capability cannot be
	// expressed in the active protocol profile.
	ErrCapabilityUnsupported = errors.New("server: capability unsupported by active profile")
	// ErrInvalidCommand reports an empty or malformed command name.
	ErrInvalidCommand = errors.New("server: invalid command")
	// ErrDuplicateCommand reports two handlers registered for one command.
	ErrDuplicateCommand = errors.New("server: duplicate command registration")
)

// Options configures a Server. Name is required; Version defaults to the
// internal build version. An empty Profile defaults to ProfileCompatible and
// an empty ProtocolVersions slice defaults to both LSP 3.17 and 3.18.
type Options struct {
	Logger              *slog.Logger
	MethodTimeouts      map[string]time.Duration
	ProcessAlive        func(processID int) bool
	Name                string
	Version             string
	Profile             protocol.Profile
	ProtocolVersions    []protocol.Version
	Middleware          []Middleware
	Timeout             time.Duration
	ProcessPollInterval time.Duration
	WatchProcess        bool
}

func normalizeOptions(options Options) (Options, error) {
	if options.Name == "" {
		return Options{}, fmt.Errorf("%w: Name must not be empty", ErrInvalidOptions)
	}
	if options.Version == "" {
		options.Version = version.Version
	}
	if options.Profile == "" {
		options.Profile = protocol.ProfileCompatible
	}
	if !options.Profile.Valid() {
		return Options{}, fmt.Errorf("%w: %w: %q", ErrInvalidOptions, protocol.ErrUnknownProfile, options.Profile)
	}
	if options.Timeout < 0 {
		return Options{}, fmt.Errorf("%w: Timeout must not be negative", ErrInvalidOptions)
	}
	for method, timeout := range options.MethodTimeouts {
		if method == "" || strings.TrimSpace(method) != method {
			return Options{}, fmt.Errorf("%w: MethodTimeouts contains invalid method %q", ErrInvalidOptions, method)
		}
		if timeout < 0 {
			return Options{}, fmt.Errorf("%w: MethodTimeouts[%q] must not be negative", ErrInvalidOptions, method)
		}
	}
	if options.ProcessPollInterval < 0 {
		return Options{}, fmt.Errorf("%w: ProcessPollInterval must not be negative", ErrInvalidOptions)
	}
	if options.ProcessPollInterval == 0 {
		options.ProcessPollInterval = time.Second
	}
	options.MethodTimeouts = maps.Clone(options.MethodTimeouts)

	if len(options.ProtocolVersions) == 0 {
		options.ProtocolVersions = []protocol.Version{protocol.V317, protocol.V318}
	}
	seen := make(map[protocol.Version]struct{}, len(options.ProtocolVersions))
	for _, supported := range options.ProtocolVersions {
		if !supported.Valid() {
			return Options{}, fmt.Errorf("%w: unsupported protocol version %q", ErrInvalidOptions, supported)
		}
		if _, duplicate := seen[supported]; duplicate {
			return Options{}, fmt.Errorf("%w: duplicate protocol version %q", ErrInvalidOptions, supported)
		}
		seen[supported] = struct{}{}
	}
	if err := validateProfileVersions(options.Profile, seen); err != nil {
		return Options{}, err
	}

	for i, middleware := range options.Middleware {
		if middleware == nil {
			return Options{}, fmt.Errorf("%w: middleware %d is nil", ErrInvalidOptions, i)
		}
	}
	if options.Logger == nil {
		options.Logger = slog.New(slog.DiscardHandler)
	}
	return options, nil
}

func validateProfileVersions(profile protocol.Profile, versions map[protocol.Version]struct{}) error {
	needs := map[protocol.Version]bool{}
	switch profile {
	case protocol.Profile317:
		needs[protocol.V317] = true
	case protocol.Profile318:
		needs[protocol.V318] = true
	case protocol.ProfileCompatible:
		needs[protocol.V317] = true
		needs[protocol.V318] = true
	}
	for _, required := range []protocol.Version{protocol.V317, protocol.V318} {
		if !needs[required] {
			continue
		}
		if _, ok := versions[required]; !ok {
			return fmt.Errorf("%w: profile %s requires protocol version %s", ErrInvalidOptions, profile, required)
		}
	}
	return nil
}
