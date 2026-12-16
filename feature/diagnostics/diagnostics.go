package diagnostics

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"

	json "encoding/json/v2"

	"github.com/phillarmonic/parlando-lsp/document"
	"github.com/phillarmonic/parlando-lsp/protocol/lsp318"
	"github.com/phillarmonic/parlando-lsp/server"
)

// Feature is the feature name carried by registration errors for this package.
const Feature = "diagnostics"

var (
	// ErrInvalidProvider reports a nil Provider passed to NewManager.
	ErrInvalidProvider = errors.New("diagnostics: provider must not be nil")
	// ErrInvalidServer reports a nil *server.Server passed to Register.
	ErrInvalidServer = errors.New("diagnostics: server must not be nil")
	// ErrInvalidSession reports a nil *server.Session used by a publisher,
	// manager or pull handler.
	ErrInvalidSession = errors.New("diagnostics: session must not be nil")
	// ErrNilSnapshot reports a nil document snapshot passed to a helper.
	ErrNilSnapshot = errors.New("diagnostics: snapshot must not be nil")
	// ErrStaleVersion reports a publish for a snapshot older than the open
	// document's current version.
	ErrStaleVersion = errors.New("diagnostics: snapshot version is older than current document version")
	// ErrInvalidDiagnostic reports a diagnostic range or field that failed
	// validation against the snapshot.
	ErrInvalidDiagnostic = errors.New("diagnostics: invalid diagnostic")
	// ErrDocumentNotOpen reports a pull request for a document that is not in
	// the session's open document set.
	ErrDocumentNotOpen = errors.New("diagnostics: document is not open")
	// ErrRefreshUnsupported reports a diagnostic refresh request when the
	// client did not advertise workspace.diagnostics.refreshSupport.
	ErrRefreshUnsupported = errors.New("diagnostics: client does not support diagnostic refresh")
)

// Provider computes diagnostics for one immutable document snapshot. Providers
// must not mutate the snapshot, read files or maintain process-global state
// unless the application injects that dependency.
type Provider interface {
	Diagnostics(ctx context.Context, snapshot *document.Snapshot) ([]lsp318.Diagnostic, error)
}

// RegistrationError is the shared provider-registration error model. It names
// the feature and LSP method whose registration failed and wraps the server's
// typed error so errors.Is and errors.As can inspect the cause.
type RegistrationError struct {
	Cause   error
	Feature string
	Method  string
}

// Error describes the failed feature registration.
func (e *RegistrationError) Error() string {
	if e == nil {
		return ""
	}
	if e.Feature == "" {
		return fmt.Sprintf("diagnostics: register %s: %v", e.Method, e.Cause)
	}
	return fmt.Sprintf("%s: register %s: %v", e.Feature, e.Method, e.Cause)
}

// Unwrap returns the underlying registration error.
func (e *RegistrationError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Cause
}

// DiagnosticError reports which diagnostic field failed validation.
type DiagnosticError struct {
	Cause error
	URI   string
	Field string
	Index int
}

// Error describes the invalid diagnostic.
func (e *DiagnosticError) Error() string {
	if e == nil {
		return ""
	}
	return fmt.Sprintf("diagnostics: %s diagnostic %d %s: %v", e.URI, e.Index, e.Field, e.Cause)
}

// Unwrap returns the validation cause.
func (e *DiagnosticError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Cause
}

// Is reports whether the error matches ErrInvalidDiagnostic as well as its
// wrapped cause.
func (e *DiagnosticError) Is(target error) bool {
	return target == ErrInvalidDiagnostic
}

func prepareDiagnostics(snapshot *document.Snapshot, session *server.Session, diagnostics []lsp318.Diagnostic, preserveOrder bool) ([]lsp318.Diagnostic, error) {
	if snapshot == nil {
		return nil, ErrNilSnapshot
	}
	prepared := make([]lsp318.Diagnostic, len(diagnostics))
	copy(prepared, diagnostics)
	uri := snapshot.URI().String()
	for index, diagnostic := range prepared {
		if field, err := validateDiagnostic(snapshot, session, diagnostic); err != nil {
			return nil, &DiagnosticError{URI: uri, Index: index, Field: field, Cause: err}
		}
	}
	if !preserveOrder {
		sortDiagnostics(prepared)
	}
	return prepared, nil
}

func validateDiagnostic(snapshot *document.Snapshot, session *server.Session, diagnostic lsp318.Diagnostic) (string, error) {
	if err := snapshot.ValidateRange(diagnostic.Range); err != nil {
		return "range", err
	}
	if diagnostic.Severity != nil && !diagnostic.Severity.Valid() {
		return "severity", fmt.Errorf("severity %d is not valid", *diagnostic.Severity)
	}
	for _, tag := range diagnostic.Tags {
		if !tag.Valid() {
			return "tags", fmt.Errorf("tag %d is not valid", tag)
		}
	}
	for index, related := range diagnostic.RelatedInformation {
		if err := validateLocation(snapshot, session, related.Location); err != nil {
			return "relatedInformation", fmt.Errorf("relatedInformation[%d]: %w", index, err)
		}
	}
	return "", nil
}

func validateLocation(snapshot *document.Snapshot, session *server.Session, location lsp318.Location) error {
	uri, err := document.ParseURI(location.URI)
	if err != nil {
		return err
	}
	switch {
	case uri.Equal(snapshot.URI()):
		return snapshot.ValidateRange(location.Range)
	case session != nil:
		if other, ok := session.Snapshot(uri.String()); ok {
			return other.ValidateRange(location.Range)
		}
	}
	return nil
}

func sortDiagnostics(diagnostics []lsp318.Diagnostic) {
	slices.SortStableFunc(diagnostics, func(left, right lsp318.Diagnostic) int {
		if order := comparePositions(left.Range.Start, right.Range.Start); order != 0 {
			return order
		}
		if order := compareSeverity(left.Severity, right.Severity); order != 0 {
			return order
		}
		if order := cmp.Compare(diagnosticMessageText(left.Message), diagnosticMessageText(right.Message)); order != 0 {
			return order
		}
		return comparePositions(left.Range.End, right.Range.End)
	})
}

func comparePositions(left, right lsp318.Position) int {
	if order := cmp.Compare(left.Line, right.Line); order != 0 {
		return order
	}
	return cmp.Compare(left.Character, right.Character)
}

func compareSeverity(left, right *lsp318.DiagnosticSeverity) int {
	leftRank := severityRank(left)
	rightRank := severityRank(right)
	if leftRank == rightRank {
		return 0
	}
	if leftRank < rightRank {
		return -1
	}
	return 1
}

func severityRank(value *lsp318.DiagnosticSeverity) uint32 {
	if value == nil {
		return ^uint32(0)
	}
	return uint32(*value)
}

func diagnosticMessageText(message lsp318.DiagnosticMessage) string {
	switch value := message.Value.(type) {
	case string:
		return value
	case lsp318.MarkupContent:
		return value.Value
	default:
		return ""
	}
}

func diagnosticResultID(snapshot *document.Snapshot, diagnostics []lsp318.Diagnostic) (string, error) {
	encoded, err := json.Marshal(diagnostics, json.Deterministic(true))
	if err != nil {
		return "", fmt.Errorf("diagnostics: encode result: %w", err)
	}
	hash := sha256.New()
	_, _ = fmt.Fprintf(hash, "%s\x00%d\x00", snapshot.URI().String(), snapshot.Version())
	_, _ = hash.Write(encoded)
	return hex.EncodeToString(hash.Sum(nil)), nil
}

func nonNilContext(ctx context.Context) context.Context {
	if ctx == nil {
		return context.Background()
	}
	return ctx
}
