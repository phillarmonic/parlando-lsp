package workspace

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/phillarmonic/parlando-lsp/document"
	"github.com/phillarmonic/parlando-lsp/protocol/lsp318"
)

var (
	// ErrFileNotFound reports a file that does not exist.
	ErrFileNotFound = errors.New("workspace: file not found")

	// ErrFilePermission reports a file the loader is not allowed to read.
	ErrFilePermission = errors.New("workspace: file permission denied")

	// ErrFileRead reports another file read failure.
	ErrFileRead = errors.New("workspace: file read failed")

	// ErrOutsideRoot reports a URI path that escapes the workspace roots.
	ErrOutsideRoot = errors.New("workspace: path escapes workspace root")

	// ErrUnsupportedScheme reports a FileLoader URI that is not a file URI.
	ErrUnsupportedScheme = errors.New("workspace: unsupported URI scheme")

	// ErrNoLoader reports a file read without a configured FileLoader.
	ErrNoLoader = errors.New("workspace: no file loader configured")
)

// FileError describes a loader or read failure and always names the URI.
type FileError struct {
	Cause     error
	URI       string
	Operation string
}

// Error returns a message naming the operation, URI and cause.
func (e *FileError) Error() string {
	op := e.Operation
	if op == "" {
		op = "read"
	}
	if e.Cause == nil {
		return fmt.Sprintf("workspace: %s %q failed", op, e.URI)
	}
	return fmt.Sprintf("workspace: %s %q: %v", op, e.URI, e.Cause)
}

// Unwrap returns the sentinel, loader or operating-system error.
func (e *FileError) Unwrap() error { return e.Cause }

// FileLoader isolates workspace file reads. Implementations receive a
// normalized URI and return its bytes or a typed error naming the URI.
type FileLoader interface {
	Load(ctx context.Context, uri string) ([]byte, error)
}

// OSLoaderOptions configures an OSLoader. Roots are workspace root paths or
// file URIs; a read outside every root returns ErrOutsideRoot unless
// AllowOutsideRoot is set.
type OSLoaderOptions struct {
	Roots            []string
	AllowOutsideRoot bool
}

// OSLoader reads files from the operating system after converting and
// validating file URIs. It is immutable after construction and safe for
// concurrent use.
type OSLoader struct {
	roots            []string
	resolvedRoots    []string
	allowOutsideRoot bool
}

// NewOSLoader creates an OSLoader. Root entries may be filesystem paths or
// file:// URIs.
func NewOSLoader(options OSLoaderOptions) (*OSLoader, error) {
	roots := make([]string, 0, len(options.Roots))
	resolvedRoots := make([]string, 0, len(options.Roots))
	for _, root := range options.Roots {
		resolved, err := resolveRoot(root)
		if err != nil {
			return nil, err
		}
		roots = append(roots, resolved)
		resolvedRoots = append(resolvedRoots, resolveSymlink(resolved))
	}
	return &OSLoader{
		roots:            roots,
		resolvedRoots:    resolvedRoots,
		allowOutsideRoot: options.AllowOutsideRoot,
	}, nil
}

// Load reads the file named by uri. The URI scheme must be file, percent
// escapes are decoded through document.ParseURI, and the resulting path must
// remain inside a configured root unless AllowOutsideRoot is enabled.
func (l *OSLoader) Load(ctx context.Context, uri string) ([]byte, error) {
	ctx = nonNilContext(ctx)
	parsed, err := document.ParseURI(uri)
	if err != nil {
		return nil, &FileError{Cause: err, URI: uri, Operation: "load"}
	}
	normalized := parsed.String()
	if !parsed.IsFile() || parsed.Path() == "" {
		return nil, &FileError{Cause: ErrUnsupportedScheme, URI: normalized, Operation: "load"}
	}
	filePath := filePathFromURI(parsed.Path())
	absolute, err := filepath.Abs(filePath)
	if err != nil {
		return nil, &FileError{Cause: err, URI: normalized, Operation: "load"}
	}
	absolute = filepath.Clean(absolute)
	if !l.allowOutsideRoot {
		if !withinRoots(l.roots, absolute) {
			return nil, &FileError{Cause: ErrOutsideRoot, URI: normalized, Operation: "load"}
		}
	}
	resolved := absolute
	if symlinked, evalErr := filepath.EvalSymlinks(absolute); evalErr == nil {
		resolved = symlinked
		if !l.allowOutsideRoot && !withinRoots(l.resolvedRoots, resolved) {
			return nil, &FileError{Cause: ErrOutsideRoot, URI: normalized, Operation: "load"}
		}
	}
	if err = ctx.Err(); err != nil {
		return nil, &FileError{Cause: err, URI: normalized, Operation: "load"}
	}
	//nolint:gosec // The path was converted from a URI and checked against the configured roots.
	data, err := os.ReadFile(resolved)
	if err != nil {
		return nil, &FileError{Cause: mapReadError(err), URI: normalized, Operation: "load"}
	}
	return data, nil
}

func withinRoots(roots []string, path string) bool {
	for _, root := range roots {
		if pathWithin(root, path) {
			return true
		}
	}
	return false
}

func resolveRoot(root string) (string, error) {
	path := root
	if strings.HasPrefix(root, "file:") {
		parsed, err := document.ParseURI(root)
		if err != nil {
			return "", &FileError{Cause: err, URI: root, Operation: "root"}
		}
		if !parsed.IsFile() || parsed.Path() == "" {
			return "", &FileError{Cause: ErrUnsupportedScheme, URI: parsed.String(), Operation: "root"}
		}
		path = filePathFromURI(parsed.Path())
	}
	absolute, err := filepath.Abs(path)
	if err != nil {
		return "", &FileError{Cause: err, URI: root, Operation: "root"}
	}
	return filepath.Clean(absolute), nil
}

func resolveSymlink(path string) string {
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		return resolved
	}
	return path
}

func filePathFromURI(uriPath string) string {
	path := filepath.FromSlash(uriPath)
	// Windows drive paths arrive as /C:/dir; drop the leading separator before
	// handing the path to filepath.Abs.
	if runtime.GOOS == "windows" && len(path) >= 3 && path[0] == '\\' && path[2] == ':' {
		path = path[1:]
	}
	return path
}

func fileURIFromPath(path string) string {
	slash := filepath.ToSlash(path)
	if rest, ok := strings.CutPrefix(slash, "//"); ok {
		host, tail, _ := strings.Cut(rest, "/")
		return (&url.URL{Scheme: "file", Host: host, Path: "/" + tail}).String()
	}
	if !strings.HasPrefix(slash, "/") {
		slash = "/" + slash
	}
	return (&url.URL{Scheme: "file", Path: slash}).String()
}

func pathWithin(root, target string) bool {
	relative, err := filepath.Rel(root, target)
	if err != nil {
		return false
	}
	if relative == "." {
		return true
	}
	return relative != ".." &&
		!strings.HasPrefix(relative, ".."+string(os.PathSeparator)) &&
		!filepath.IsAbs(relative)
}

func mapReadError(err error) error {
	switch {
	case errors.Is(err, os.ErrNotExist):
		return fmt.Errorf("%w: %w", ErrFileNotFound, err)
	case errors.Is(err, os.ErrPermission):
		return fmt.Errorf("%w: %w", ErrFilePermission, err)
	default:
		return fmt.Errorf("%w: %w", ErrFileRead, err)
	}
}

// DocumentSource supplies open document snapshots to an Overlay. A
// *document.Store and *State both implement it.
type DocumentSource interface {
	Snapshot(uri string) (*document.Snapshot, bool)
}

// OverlayOptions configures an Overlay.
type OverlayOptions struct {
	Documents DocumentSource
	Loader    FileLoader
	Encoding  lsp318.PositionEncodingKind
}

// Overlay resolves workspace file contents: open snapshots shadow files on
// disk. It never holds disk content and is safe for concurrent use.
type Overlay struct {
	documents DocumentSource
	loader    FileLoader
	encoding  lsp318.PositionEncodingKind
}

// NewOverlay creates an Overlay. An empty encoding inherits the document
// source encoding when it exposes one, or defaults to utf-16.
func NewOverlay(options OverlayOptions) (*Overlay, error) {
	encoding := options.Encoding
	if encoding == "" {
		if provider, ok := options.Documents.(interface {
			Encoding() lsp318.PositionEncodingKind
		}); ok {
			encoding = provider.Encoding()
		}
	}
	normalized, err := normalizeEncoding(encoding)
	if err != nil {
		return nil, err
	}
	return &Overlay{
		documents: options.Documents,
		loader:    options.Loader,
		encoding:  normalized,
	}, nil
}

// Encoding returns the encoding used for disk-backed snapshots.
func (o *Overlay) Encoding() lsp318.PositionEncodingKind { return o.encoding }

// Read returns a snapshot for uri. An open document snapshot is preferred; a
// file from disk is loaded through FileLoader and returned as a version-less
// snapshot with version 0. Errors are typed *FileError values naming the URI.
func (o *Overlay) Read(ctx context.Context, uri string) (*document.Snapshot, error) {
	ctx = nonNilContext(ctx)
	parsed, err := document.ParseURI(uri)
	if err != nil {
		return nil, &FileError{Cause: err, URI: uri, Operation: "read"}
	}
	normalized := parsed.String()
	if o.documents != nil {
		if snapshot, ok := o.documents.Snapshot(normalized); ok {
			return snapshot, nil
		}
	}
	if o.loader == nil {
		return nil, &FileError{Cause: ErrNoLoader, URI: normalized, Operation: "read"}
	}
	data, err := o.loader.Load(ctx, normalized)
	if err != nil {
		if fileErr, ok := errors.AsType[*FileError](err); ok && fileErr.URI != "" {
			return nil, fileErr
		}
		return nil, &FileError{Cause: err, URI: normalized, Operation: "read"}
	}
	return document.NewSnapshot(parsed, 0, string(data), o.encoding)
}

func normalizeEncoding(encoding lsp318.PositionEncodingKind) (lsp318.PositionEncodingKind, error) {
	switch encoding {
	case "":
		return lsp318.PositionEncodingKindUTF16, nil
	case lsp318.PositionEncodingKindUTF8,
		lsp318.PositionEncodingKindUTF16,
		lsp318.PositionEncodingKindUTF32:
		return encoding, nil
	default:
		return "", fmt.Errorf("%w: %q", document.ErrInvalidEncoding, encoding)
	}
}
