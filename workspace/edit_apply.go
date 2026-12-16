package workspace

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"

	"github.com/phillarmonic/parlando-lsp/document"
	"github.com/phillarmonic/parlando-lsp/protocol"
	"github.com/phillarmonic/parlando-lsp/protocol/lsp318"
)

var (
	// ErrNilState reports ApplyEdit called with a nil state.
	ErrNilState = errors.New("workspace: nil workspace state")

	// ErrVersionMismatch reports a versioned edit against a different open
	// document version.
	ErrVersionMismatch = errors.New("workspace: document version mismatch")

	// ErrDocumentNotOpen reports a versioned edit for a document that is not
	// open in the state.
	ErrDocumentNotOpen = errors.New("workspace: document is not open")

	// ErrFileExists reports a create or rename whose target already exists and
	// neither overwrite nor ignoreIfExists allows it.
	ErrFileExists = errors.New("workspace: file already exists")

	// ErrDirectoryNotEmpty reports a non-recursive delete of a non-empty folder.
	ErrDirectoryNotEmpty = errors.New("workspace: directory is not empty")

	// ErrInvalidVersion reports an open document version that cannot advance.
	ErrInvalidVersion = errors.New("workspace: document version cannot advance")
)

// OperationKind identifies one structured operation in an ApplyResult.
type OperationKind string

// Operation kinds reported by ApplyEdit and DryRunEdit.
const (
	OperationEdit   OperationKind = "edit"
	OperationCreate OperationKind = "create"
	OperationRename OperationKind = "rename"
	OperationDelete OperationKind = "delete"
)

// ApplyError names the failing operation index and its cause.
type ApplyError struct {
	Cause     error
	URI       string
	Kind      string
	Operation int
}

// Error returns a message naming the operation index, URI and cause.
func (e *ApplyError) Error() string {
	target := fmt.Sprintf("workspace: operation %d", e.Operation)
	if e.Kind != "" {
		target += " (" + e.Kind
		if e.URI != "" {
			target += " " + e.URI
		}
		target += ")"
	} else if e.URI != "" {
		target += " (" + e.URI + ")"
	}
	if e.Cause == nil {
		return target + " failed"
	}
	return target + ": " + e.Cause.Error()
}

// Unwrap returns the cause so errors.Is and errors.As reach typed failures.
func (e *ApplyError) Unwrap() error { return e.Cause }

// AppliedOperation describes one operation an edit applies or would apply.
type AppliedOperation struct {
	Version *int32
	Kind    OperationKind
	URI     string
	OldURI  string
	NewURI  string
	Skipped bool
}

// UsedAnnotation records one change annotation referenced by an edit.
type UsedAnnotation struct {
	Annotation lsp318.ChangeAnnotation
	ID         string
}

// ApplyResult reports structured operations and the annotations they used.
type ApplyResult struct {
	Operations           []AppliedOperation
	Annotations          []UsedAnnotation
	RequiresConfirmation bool
}

// StateOptions configures an in-memory State.
type StateOptions struct {
	Loader   FileLoader
	Files    map[string]string
	Encoding lsp318.PositionEncodingKind
}

// State is a concurrency-safe in-memory workspace: open documents, virtual
// files and folders. ApplyEdit mutates it atomically and never writes to disk.
type State struct {
	loader   FileLoader
	open     map[string]document.OpenDocument
	files    map[string]string
	dirs     map[string]struct{}
	encoding lsp318.PositionEncodingKind
	mu       sync.RWMutex
}

// NewState creates an empty State. Files maps normalized URIs to initial
// in-memory contents. An empty encoding defaults to utf-16.
func NewState(options StateOptions) (*State, error) {
	encoding, err := normalizeEncoding(options.Encoding)
	if err != nil {
		return nil, err
	}
	state := &State{
		loader:   options.Loader,
		open:     make(map[string]document.OpenDocument),
		files:    make(map[string]string),
		dirs:     make(map[string]struct{}),
		encoding: encoding,
	}
	for uri, content := range options.Files {
		parsed, parseErr := document.ParseURI(uri)
		if parseErr != nil {
			return nil, fmt.Errorf("%w: initial file %q: %w", ErrInvalidEdit, uri, parseErr)
		}
		state.files[parsed.String()] = content
	}
	return state, nil
}

// Encoding returns the position encoding used for snapshots.
func (s *State) Encoding() lsp318.PositionEncodingKind { return s.encoding }

// DidOpen opens a document with an immutable snapshot. A duplicate open
// replaces the record and returns document.ErrDuplicateOpen.
func (s *State) DidOpen(params lsp318.DidOpenTextDocumentParams) error {
	item := params.TextDocument
	parsed, err := document.ParseURI(item.URI)
	if err != nil {
		return err
	}
	snapshot, err := document.NewSnapshot(parsed, item.Version, item.Text, s.encoding)
	if err != nil {
		return err
	}
	record := document.OpenDocument{URI: parsed, LanguageID: item.LanguageID, Snapshot: snapshot}
	key := parsed.String()

	s.mu.Lock()
	_, existed := s.open[key]
	s.open[key] = record
	s.mu.Unlock()
	if existed {
		return fmt.Errorf("%w: %s", document.ErrDuplicateOpen, key)
	}
	return nil
}

// DidClose removes an open document.
func (s *State) DidClose(params lsp318.DidCloseTextDocumentParams) error {
	parsed, err := document.ParseURI(params.TextDocument.URI)
	if err != nil {
		return err
	}
	key := parsed.String()
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.open[key]; !ok {
		return fmt.Errorf("%w: %s", document.ErrDocumentNotOpen, key)
	}
	delete(s.open, key)
	return nil
}

// Snapshot returns the open snapshot for uri, or false when it is not open.
func (s *State) Snapshot(uri string) (*document.Snapshot, bool) {
	record, ok := s.Document(uri)
	if !ok {
		return nil, false
	}
	return record.Snapshot, true
}

// Document returns the open document record for uri.
func (s *State) Document(uri string) (document.OpenDocument, bool) {
	parsed, err := document.ParseURI(uri)
	if err != nil {
		return document.OpenDocument{}, false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	record, ok := s.open[parsed.String()]
	return record, ok
}

// SetFile sets an in-memory file content under a normalized URI.
func (s *State) SetFile(uri, content string) error {
	parsed, err := document.ParseURI(uri)
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.files[parsed.String()] = content
	s.mu.Unlock()
	return nil
}

// File returns an in-memory file content.
func (s *State) File(uri string) (string, bool) {
	parsed, err := document.ParseURI(uri)
	if err != nil {
		return "", false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	content, ok := s.files[parsed.String()]
	return content, ok
}

// Read resolves an open snapshot, then an in-memory file, then FileLoader.
// Disk-backed snapshots are version-less with version 0.
func (s *State) Read(ctx context.Context, uri string) (*document.Snapshot, error) {
	ctx = nonNilContext(ctx)
	parsed, err := document.ParseURI(uri)
	if err != nil {
		return nil, &FileError{Cause: err, URI: uri, Operation: "read"}
	}
	normalized := parsed.String()
	s.mu.RLock()
	if record, ok := s.open[normalized]; ok {
		s.mu.RUnlock()
		return record.Snapshot, nil
	}
	if content, ok := s.files[normalized]; ok {
		s.mu.RUnlock()
		return document.NewSnapshot(parsed, 0, content, s.encoding)
	}
	loader := s.loader
	encoding := s.encoding
	s.mu.RUnlock()
	if loader == nil {
		return nil, &FileError{Cause: ErrNoLoader, URI: normalized, Operation: "read"}
	}
	data, err := loader.Load(ctx, normalized)
	if err != nil {
		if fileErr, ok := errors.AsType[*FileError](err); ok && fileErr.URI != "" {
			return nil, fileErr
		}
		return nil, &FileError{Cause: err, URI: normalized, Operation: "read"}
	}
	return document.NewSnapshot(parsed, 0, string(data), encoding)
}

// ApplyEdit applies edit to state atomically. documentChanges runs in order and
// ignores changes; otherwise changes runs in URI order. If any operation fails,
// no change takes effect and open documents keep their versions.
func ApplyEdit(state *State, edit Edit) (ApplyResult, error) {
	return ApplyEditContext(context.Background(), state, edit)
}

// ApplyEditContext is ApplyEdit with a context for FileLoader reads.
func ApplyEditContext(ctx context.Context, state *State, edit Edit) (ApplyResult, error) {
	if state == nil {
		return ApplyResult{}, ErrNilState
	}
	ctx = nonNilContext(ctx)
	state.mu.Lock()
	defer state.mu.Unlock()
	draft := draftFromStateLocked(state)
	result, err := applyDraft(ctx, state, draft, edit)
	if err != nil {
		return ApplyResult{}, err
	}
	state.open = make(map[string]document.OpenDocument, len(draft.open))
	for key, record := range draft.open {
		state.open[key] = record.doc
	}
	state.files = draft.files
	state.dirs = draft.dirs
	return result, nil
}

// DryRunEdit validates edit against a copy of state and reports would-be
// operations without mutating state.
func DryRunEdit(state *State, edit Edit) (ApplyResult, error) {
	return DryRunEditContext(context.Background(), state, edit)
}

// DryRunEditContext is DryRunEdit with a context for FileLoader reads.
func DryRunEditContext(ctx context.Context, state *State, edit Edit) (ApplyResult, error) {
	if state == nil {
		return ApplyResult{}, ErrNilState
	}
	ctx = nonNilContext(ctx)
	state.mu.RLock()
	draft := draftFromStateLocked(state)
	state.mu.RUnlock()
	return applyDraft(ctx, state, draft, edit)
}

type draftOpen struct {
	doc   document.OpenDocument
	dirty bool
}

type draftState struct {
	files       map[string]string
	dirs        map[string]struct{}
	open        map[string]draftOpen
	annotations map[string]lsp318.ChangeAnnotation
	used        map[string]struct{}
	usedList    []UsedAnnotation
	operations  []AppliedOperation
}

func draftFromStateLocked(state *State) *draftState {
	draft := &draftState{
		files:       maps.Clone(state.files),
		dirs:        maps.Clone(state.dirs),
		open:        make(map[string]draftOpen, len(state.open)),
		annotations: nil,
		used:        make(map[string]struct{}),
	}
	for key, record := range state.open {
		draft.open[key] = draftOpen{doc: record}
	}
	return draft
}

func applyDraft(ctx context.Context, state *State, draft *draftState, edit Edit) (ApplyResult, error) {
	draft.annotations = edit.annotations
	var err error
	if edit.documentChangesPresent {
		err = applyDocumentChanges(ctx, state, draft, edit.documentChanges)
	} else {
		err = applyChanges(ctx, state, draft, edit.changes)
	}
	if err != nil {
		return ApplyResult{}, err
	}
	if err := finalizeOpenVersions(draft); err != nil {
		return ApplyResult{}, err
	}
	result := ApplyResult{
		Operations:  slices.Clone(draft.operations),
		Annotations: slices.Clone(draft.usedList),
	}
	for _, used := range draft.usedList {
		if used.Annotation.NeedsConfirmation != nil && *used.Annotation.NeedsConfirmation {
			result.RequiresConfirmation = true
		}
	}
	return result, nil
}

func applyDocumentChanges(ctx context.Context, state *State, draft *draftState, operations []lsp318.WorkspaceEditDocumentChanges) error {
	for index, raw := range operations {
		kind, uri := describeOperation(raw)
		var err error
		switch value := raw.Value.(type) {
		case lsp318.TextDocumentEdit:
			err = applyTextDocumentEdit(ctx, state, draft, value)
		case lsp318.CreateFile:
			err = applyCreateFile(draft, value)
		case lsp318.RenameFile:
			err = applyRenameFile(draft, value)
		case lsp318.DeleteFile:
			err = applyDeleteFile(draft, value)
		default:
			err = fmt.Errorf("%w: unsupported operation %T", ErrInvalidEdit, raw.Value)
		}
		if err != nil {
			return &ApplyError{Cause: err, URI: uri, Kind: kind, Operation: index}
		}
	}
	return nil
}

func applyChanges(ctx context.Context, state *State, draft *draftState, changes map[document.URI][]lsp318.TextEdit) error {
	uris := make([]document.URI, 0, len(changes))
	for uri := range changes {
		uris = append(uris, uri)
	}
	slices.SortFunc(uris, func(a, b document.URI) int {
		return strings.Compare(a.String(), b.String())
	})
	for index, uri := range uris {
		if err := applyTextEdits(ctx, state, draft, uri, protocol.NullOf[int32](), changes[uri]); err != nil {
			return &ApplyError{Cause: err, URI: uri.String(), Kind: string(OperationEdit), Operation: index}
		}
	}
	return nil
}

func applyTextDocumentEdit(ctx context.Context, state *State, draft *draftState, edit lsp318.TextDocumentEdit) error {
	parsed, err := document.ParseURI(edit.TextDocument.URI)
	if err != nil {
		return err
	}
	version := protocol.NullOf[int32]()
	if checked, ok := edit.TextDocument.Version.Get(); ok {
		version = protocol.Some(checked)
	}
	plain := make([]lsp318.TextEdit, len(edit.Edits))
	for index, raw := range edit.Edits {
		switch concrete := raw.Value.(type) {
		case lsp318.TextEdit:
			plain[index] = concrete
		case lsp318.AnnotatedTextEdit:
			if err := draft.useAnnotation(concrete.AnnotationID); err != nil {
				return fmt.Errorf("edit %d: %w", index, err)
			}
			plain[index] = lsp318.TextEdit{Range: concrete.Range, NewText: concrete.NewText}
		case lsp318.SnippetTextEdit:
			if concrete.AnnotationID != nil {
				if err := draft.useAnnotation(*concrete.AnnotationID); err != nil {
					return fmt.Errorf("edit %d: %w", index, err)
				}
			}
			return fmt.Errorf("edit %d: %w", index, document.ErrUnsupportedSnippet)
		default:
			return fmt.Errorf("edit %d: %w: unsupported value %T", index, ErrInvalidEdit, raw.Value)
		}
	}
	return applyTextEdits(ctx, state, draft, parsed, version, plain)
}

func applyTextEdits(ctx context.Context, state *State, draft *draftState, uri document.URI, version protocol.Nullable[int32], edits []lsp318.TextEdit) error {
	key := uri.String()
	record, open := draft.open[key]
	var text string
	var encoding lsp318.PositionEncodingKind
	if open {
		if expected, checked := version.Get(); checked && expected != record.doc.Snapshot.Version() {
			return fmt.Errorf("%w: %s has version %d, edit requires %d",
				ErrVersionMismatch, key, record.doc.Snapshot.Version(), expected)
		}
		text = record.doc.Snapshot.Text()
		encoding = record.doc.Snapshot.Encoding()
	} else {
		if _, checked := version.Get(); checked {
			return fmt.Errorf("%w: %s", ErrDocumentNotOpen, key)
		}
		content, exists := draft.files[resourceKey(uri)]
		if !exists {
			if state.loader == nil {
				return &FileError{Cause: ErrFileNotFound, URI: key, Operation: "edit"}
			}
			data, err := state.loader.Load(ctx, key)
			if err != nil {
				if fileErr, ok := errors.AsType[*FileError](err); ok && fileErr.URI != "" {
					return fileErr
				}
				return &FileError{Cause: err, URI: key, Operation: "edit"}
			}
			content = string(data)
		}
		text = content
		encoding = state.encoding
	}

	versionNumber := int32(0)
	if open {
		versionNumber = record.doc.Snapshot.Version()
	}
	snapshot, err := document.NewSnapshot(uri, versionNumber, text, encoding)
	if err != nil {
		return err
	}
	newText, err := document.ApplyTextEdits(snapshot, edits)
	if err != nil {
		return err
	}
	updated, err := document.NewSnapshot(uri, snapshot.Version(), newText, encoding)
	if err != nil {
		return err
	}
	if open {
		record.doc.Snapshot = updated
		record.dirty = true
		draft.open[key] = record
		next, advanceErr := nextVersion(snapshot.Version())
		if advanceErr != nil {
			return advanceErr
		}
		draft.operations = append(draft.operations, AppliedOperation{
			Kind:    OperationEdit,
			URI:     key,
			Version: &next,
		})
	} else {
		draft.files[resourceKey(uri)] = newText
		draft.operations = append(draft.operations, AppliedOperation{Kind: OperationEdit, URI: key})
	}
	return nil
}
