package document

import (
	"errors"
	"fmt"

	"github.com/phillarmonic/parlando-lsp/protocol/lsp318"
)

// ErrInvalidChange reports a content change event that cannot be applied.
var ErrInvalidChange = errors.New("document: invalid content change")

// ChangeError describes a rejected content change event by its array index.
type ChangeError struct {
	Cause  error
	Reason string
	Index  int
}

// Error returns a message naming the change index and reason.
func (e *ChangeError) Error() string {
	if e.Cause != nil {
		return fmt.Sprintf("document: content change %d: %s: %v", e.Index, e.Reason, e.Cause)
	}
	return fmt.Sprintf("document: content change %d: %s", e.Index, e.Reason)
}

// Unwrap returns the underlying range or change error.
func (e *ChangeError) Unwrap() error { return e.Cause }

// Is matches ErrInvalidChange and any sentinel carried by Cause.
func (e *ChangeError) Is(target error) bool {
	if target == ErrInvalidChange {
		return true
	}
	return e.Cause != nil && errors.Is(e.Cause, target)
}

// applyChangeArray applies changes in array order to snapshot and returns the
// resulting text. Each change sees the result of the previous one. No caller
// state is modified when a change fails.
func applyChangeArray(snapshot *Snapshot, changes []lsp318.TextDocumentContentChangeEvent) (string, error) {
	current := snapshot
	for index, change := range changes {
		next, err := applyChange(current, change)
		if err != nil {
			return "", &ChangeError{Index: index, Reason: errReason(err), Cause: err}
		}
		current = next
	}
	return current.Text(), nil
}

func applyChange(snapshot *Snapshot, change lsp318.TextDocumentContentChangeEvent) (*Snapshot, error) {
	switch value := change.Value.(type) {
	case lsp318.TextDocumentContentChangeWholeDocument:
		return replaceText(snapshot, value.Text)
	case *lsp318.TextDocumentContentChangeWholeDocument:
		if value == nil {
			return nil, fmt.Errorf("%w: nil whole-document change", ErrInvalidChange)
		}
		return replaceText(snapshot, value.Text)
	case lsp318.TextDocumentContentChangePartial:
		return replaceRange(snapshot, value)
	case *lsp318.TextDocumentContentChangePartial:
		if value == nil {
			return nil, fmt.Errorf("%w: nil partial change", ErrInvalidChange)
		}
		return replaceRange(snapshot, *value)
	default:
		return nil, fmt.Errorf("%w: unsupported event value %T", ErrInvalidChange, change.Value)
	}
}

func replaceText(snapshot *Snapshot, text string) (*Snapshot, error) {
	return NewSnapshot(snapshot.URI(), snapshot.Version(), text, snapshot.Encoding())
}

func replaceRange(snapshot *Snapshot, change lsp318.TextDocumentContentChangePartial) (*Snapshot, error) {
	start, end, err := snapshot.RangeOffsetsClamped(change.Range)
	if err != nil {
		return nil, err
	}
	text := snapshot.Text()
	replacement := text[:start] + change.Text + text[end:]
	return NewSnapshot(snapshot.URI(), snapshot.Version(), replacement, snapshot.Encoding())
}

func errReason(err error) string {
	if errors.Is(err, ErrInvalidRange) {
		return "invalid range"
	}
	return "cannot apply change"
}
