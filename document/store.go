package document

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sync"

	"github.com/phillarmonic/parlando-lsp/protocol/lsp318"
)

var (
	// ErrDocumentNotOpen reports a synchronization notification for a URI that
	// is not in the open-document set.
	ErrDocumentNotOpen = errors.New("document: document is not open")

	// ErrDuplicateOpen reports a didOpen notification for a URI that is
	// already open. The store logs the violation and still replaces the record.
	ErrDuplicateOpen = errors.New("document: duplicate didOpen")

	// ErrStaleVersion reports a didChange whose version is not greater than
	// the open document's current version.
	ErrStaleVersion = errors.New("document: stale document version")

	// ErrSaveNotRegistered reports a didSave when neither a save notification
	// nor a save handler is registered with the store.
	ErrSaveNotRegistered = errors.New("document: didSave is not registered")
)

// SaveHandler receives the snapshot of a saved document.
type SaveHandler func(ctx context.Context, snapshot *Snapshot)

// WillSaveHandler receives the snapshot of a document about to be saved.
type WillSaveHandler func(ctx context.Context, snapshot *Snapshot, reason lsp318.TextDocumentSaveReason) error

// WillSaveWaitUntilHandler returns the edits to apply before a document is
// saved. The store returns these edits to the client without applying them.
type WillSaveWaitUntilHandler func(ctx context.Context, snapshot *Snapshot, reason lsp318.TextDocumentSaveReason) ([]lsp318.TextEdit, error)

// StoreOptions configures a document Store.
type StoreOptions struct {
	Logger                   *slog.Logger
	SaveHandler              SaveHandler
	WillSaveHandler          WillSaveHandler
	WillSaveWaitUntilHandler WillSaveWaitUntilHandler
	Encoding                 lsp318.PositionEncodingKind
	SaveNotifications        bool
}

// OpenDocument is the store record for one open document: its normalized URI,
// language identifier and current immutable snapshot.
type OpenDocument struct {
	Snapshot   *Snapshot
	URI        URI
	LanguageID lsp318.LanguageKind
}

// Store owns the open-document set and applies ordered LSP synchronization
// notifications. All methods are safe for concurrent use.
type Store struct {
	docs            map[string]OpenDocument
	logger          *slog.Logger
	saveHandler     SaveHandler
	willSave        WillSaveHandler
	willSavePending WillSaveWaitUntilHandler
	encoding        lsp318.PositionEncodingKind
	mu              sync.RWMutex
	saveNotify      bool
}

// NewStore creates an empty store using options. An unsupported encoding
// returns an error matching ErrInvalidEncoding.
func NewStore(options StoreOptions) (*Store, error) {
	encoding, err := normalizeEncoding(options.Encoding)
	if err != nil {
		return nil, err
	}
	logger := options.Logger
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	return &Store{
		docs:            make(map[string]OpenDocument),
		encoding:        encoding,
		logger:          logger,
		saveNotify:      options.SaveNotifications,
		saveHandler:     options.SaveHandler,
		willSave:        options.WillSaveHandler,
		willSavePending: options.WillSaveWaitUntilHandler,
	}, nil
}

// Encoding returns the position encoding the store creates snapshots with.
func (s *Store) Encoding() lsp318.PositionEncodingKind { return s.encoding }

// Document returns the open record for uri, normalized before lookup.
func (s *Store) Document(uri string) (OpenDocument, bool) {
	parsed, err := ParseURI(uri)
	if err != nil {
		return OpenDocument{}, false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	record, ok := s.docs[parsed.String()]
	return record, ok
}

// Snapshot returns the current immutable snapshot for uri, normalized before
// lookup. Handlers may keep the returned snapshot after the document closes
// or changes.
func (s *Store) Snapshot(uri string) (*Snapshot, bool) {
	record, ok := s.Document(uri)
	if !ok {
		return nil, false
	}
	return record.Snapshot, true
}

// Snapshots returns the current immutable snapshots of every open document,
// ordered by normalized URI.
func (s *Store) Snapshots() []*Snapshot {
	s.mu.RLock()
	defer s.mu.RUnlock()
	keys := make([]string, 0, len(s.docs))
	for key := range s.docs {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	snapshots := make([]*Snapshot, 0, len(keys))
	for _, key := range keys {
		snapshots = append(snapshots, s.docs[key].Snapshot)
	}
	return snapshots
}

// DidOpen adds a document to the open set. A duplicate didOpen is logged with
// the URI and versions, and the new text and version replace the record.
func (s *Store) DidOpen(params lsp318.DidOpenTextDocumentParams) error {
	item := params.TextDocument
	uri, err := ParseURI(item.URI)
	if err != nil {
		s.logViolation("invalid URI in didOpen", item.URI, 0, item.Version)
		return err
	}
	snapshot, err := NewSnapshot(uri, item.Version, item.Text, s.encoding)
	if err != nil {
		return err
	}
	record := OpenDocument{
		URI:        uri,
		LanguageID: item.LanguageID,
		Snapshot:   snapshot,
	}

	s.mu.Lock()
	previous, exists := s.docs[uri.String()]
	s.docs[uri.String()] = record
	s.mu.Unlock()

	if exists {
		s.logViolation("duplicate didOpen replaced open document", uri.String(), previous.Snapshot.Version(), item.Version)
		return fmt.Errorf("%w: %s at version %d replacing version %d",
			ErrDuplicateOpen, uri.String(), item.Version, previous.Snapshot.Version())
	}
	return nil
}

// DidChange applies a full or incremental content change array atomically.
// The version must increase. A rejected array leaves the previous content and
// version in place.
func (s *Store) DidChange(params lsp318.DidChangeTextDocumentParams) error {
	identifier := params.TextDocument
	uri, err := ParseURI(identifier.URI)
	if err != nil {
		s.logViolation("invalid URI in didChange", identifier.URI, 0, identifier.Version)
		return err
	}
	key := uri.String()

	s.mu.Lock()
	defer s.mu.Unlock()
	record, ok := s.docs[key]
	if !ok {
		s.logViolation("didChange for unopened document", key, 0, identifier.Version)
		return fmt.Errorf("%w: %s", ErrDocumentNotOpen, key)
	}
	current := record.Snapshot
	if identifier.Version <= current.Version() {
		s.logViolation("didChange version did not increase", key, current.Version(), identifier.Version)
		return fmt.Errorf("%w: %s has version %d, received %d",
			ErrStaleVersion, key, current.Version(), identifier.Version)
	}

	updated, err := applyChangeArray(current, params.ContentChanges)
	if err != nil {
		s.logViolation("didChange rejected", key, current.Version(), identifier.Version)
		return err
	}
	snapshot, err := NewSnapshot(uri, identifier.Version, updated, s.encoding)
	if err != nil {
		return err
	}
	record.Snapshot = snapshot
	s.docs[key] = record
	return nil
}

// DidSave updates an open document only when a save notification or save
// handler is registered. When params carries text, the snapshot text is
// replaced at the current version.
func (s *Store) DidSave(ctx context.Context, params lsp318.DidSaveTextDocumentParams) error {
	uri, err := ParseURI(params.TextDocument.URI)
	if err != nil {
		s.logViolation("invalid URI in didSave", params.TextDocument.URI, 0, 0)
		return err
	}
	key := uri.String()

	s.mu.Lock()
	record, ok := s.docs[key]
	if !ok {
		s.mu.Unlock()
		s.logViolation("didSave for unopened document", key, 0, 0)
		return fmt.Errorf("%w: %s", ErrDocumentNotOpen, key)
	}
	if !s.saveNotify && s.saveHandler == nil {
		currentVersion := record.Snapshot.Version()
		s.mu.Unlock()
		s.logViolation("didSave is not registered", key, currentVersion, currentVersion)
		return fmt.Errorf("%w: %s", ErrSaveNotRegistered, key)
	}
	snapshot := record.Snapshot
	if params.Text != nil {
		snapshot, err = NewSnapshot(uri, snapshot.Version(), *params.Text, s.encoding)
		if err != nil {
			s.mu.Unlock()
			return err
		}
		record.Snapshot = snapshot
		s.docs[key] = record
	}
	handler := s.saveHandler
	s.mu.Unlock()

	if handler != nil {
		handler(contextOrBackground(ctx), snapshot)
	}
	return nil
}

// DidClose removes an open document from the open set. Existing snapshots
// remain valid and readable by handlers that already hold them.
func (s *Store) DidClose(params lsp318.DidCloseTextDocumentParams) error {
	uri, err := ParseURI(params.TextDocument.URI)
	if err != nil {
		s.logViolation("invalid URI in didClose", params.TextDocument.URI, 0, 0)
		return err
	}
	key := uri.String()

	s.mu.Lock()
	record, ok := s.docs[key]
	if !ok {
		s.mu.Unlock()
		s.logViolation("didClose for unopened document", key, 0, 0)
		return fmt.Errorf("%w: %s", ErrDocumentNotOpen, key)
	}
	delete(s.docs, key)
	s.mu.Unlock()
	s.logger.Debug("closed document", "uri", key, "version", record.Snapshot.Version())
	return nil
}

// WillSave dispatches textDocument/willSave only when a handler is registered.
func (s *Store) WillSave(ctx context.Context, params lsp318.WillSaveTextDocumentParams) error {
	handler := s.willSave
	if handler == nil {
		return nil
	}
	uri, err := ParseURI(params.TextDocument.URI)
	if err != nil {
		s.logViolation("invalid URI in willSave", params.TextDocument.URI, 0, 0)
		return err
	}
	key := uri.String()
	snapshot, ok := s.Snapshot(key)
	if !ok {
		s.logViolation("willSave for unopened document", key, 0, 0)
		return fmt.Errorf("%w: %s", ErrDocumentNotOpen, key)
	}
	return handler(contextOrBackground(ctx), snapshot, params.Reason)
}

// WillSaveWaitUntil dispatches textDocument/willSaveWaitUntil to the
// registered handler and returns its edits, or an empty slice when no handler
// is registered.
func (s *Store) WillSaveWaitUntil(ctx context.Context, params lsp318.WillSaveTextDocumentParams) ([]lsp318.TextEdit, error) {
	handler := s.willSavePending
	if handler == nil {
		return []lsp318.TextEdit{}, nil
	}
	uri, err := ParseURI(params.TextDocument.URI)
	if err != nil {
		s.logViolation("invalid URI in willSaveWaitUntil", params.TextDocument.URI, 0, 0)
		return nil, err
	}
	key := uri.String()
	snapshot, ok := s.Snapshot(key)
	if !ok {
		s.logViolation("willSaveWaitUntil for unopened document", key, 0, 0)
		return nil, fmt.Errorf("%w: %s", ErrDocumentNotOpen, key)
	}
	edits, err := handler(contextOrBackground(ctx), snapshot, params.Reason)
	if err != nil {
		return nil, err
	}
	if edits == nil {
		return []lsp318.TextEdit{}, nil
	}
	return edits, nil
}

func (s *Store) logViolation(reason, uri string, currentVersion, version int32) {
	s.logger.Warn("document protocol violation",
		"reason", reason,
		"uri", uri,
		"currentVersion", currentVersion,
		"version", version,
	)
}

func contextOrBackground(ctx context.Context) context.Context {
	if ctx == nil {
		return context.Background()
	}
	return ctx
}
