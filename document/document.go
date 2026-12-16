package document

import "github.com/phillarmonic/parlando-lsp/protocol/lsp318"

// Snapshot is an immutable view of a document at one URI, version, text and
// position encoding. Handlers retain the snapshot they read so later changes
// cannot alter a result mid-flight. All methods are safe for concurrent use.
type Snapshot struct {
	uri      URI
	text     string
	encoding lsp318.PositionEncodingKind
	lines    LineIndex
	version  int32
}

// NewSnapshot creates an immutable snapshot for uri, version and text under
// encoding. An empty encoding uses the LSP default, utf-16. An unsupported
// encoding returns an error wrapping ErrInvalidEncoding.
func NewSnapshot(uri URI, version int32, text string, encoding lsp318.PositionEncodingKind) (*Snapshot, error) {
	if !uri.Valid() {
		return nil, &URIError{Reason: "zero URI"}
	}
	normalized, err := normalizeEncoding(encoding)
	if err != nil {
		return nil, err
	}
	return &Snapshot{
		uri:      uri,
		version:  version,
		text:     text,
		lines:    NewLineIndex(text),
		encoding: normalized,
	}, nil
}

// URI returns the snapshot's normalized document URI.
func (s *Snapshot) URI() URI { return s.uri }

// Version returns the snapshot's document version.
func (s *Snapshot) Version() int32 { return s.version }

// Text returns the immutable UTF-8 document text.
func (s *Snapshot) Text() string { return s.text }

// Lines returns the snapshot's immutable line index.
func (s *Snapshot) Lines() LineIndex { return s.lines }

// Encoding returns the snapshot's position encoding.
func (s *Snapshot) Encoding() lsp318.PositionEncodingKind { return s.encoding }
