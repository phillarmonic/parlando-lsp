package server

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"sync"

	"github.com/phillarmonic/parlando-lsp/protocol"
	"github.com/phillarmonic/parlando-lsp/protocol/lsp318"
)

var (
	// ErrInvalidProgressToken reports a missing partial-result token or a
	// ProgressToken value that is neither an int32 nor a string.
	ErrInvalidProgressToken = errors.New("server: invalid progress token")
	// ErrProgressTokenInUse reports a second active progress stream using a
	// token that has not terminated yet.
	ErrProgressTokenInUse = errors.New("server: progress token already in use")
	// ErrProgressEnded reports a report sent after the progress stream ended.
	ErrProgressEnded = errors.New("server: progress already ended")
)

type progressReservation struct{}

type progressTracker struct {
	active map[string]*progressReservation
	mu     sync.Mutex
	next   uint64
}

func newProgressTracker() *progressTracker {
	return &progressTracker{active: make(map[string]*progressReservation)}
}

func progressTokenKey(token lsp318.ProgressToken) (string, error) {
	switch value := token.Value.(type) {
	case string:
		return "s:" + value, nil
	case int32:
		return "n:" + strconv.FormatInt(int64(value), 10), nil
	default:
		return "", fmt.Errorf("%w: unsupported value type %T", ErrInvalidProgressToken, token.Value)
	}
}

func (t *progressTracker) allocateTokenLocked() lsp318.ProgressToken {
	for {
		t.next++
		candidate := lsp318.NewProgressTokenFromString("parlando/progress/" + strconv.FormatUint(t.next, 10))
		key, err := progressTokenKey(candidate)
		if err != nil {
			continue
		}
		if _, used := t.active[key]; !used {
			return candidate
		}
	}
}

func (t *progressTracker) allocateToken() lsp318.ProgressToken {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.allocateTokenLocked()
}

func (t *progressTracker) reserve(token lsp318.ProgressToken, allocate bool) (lsp318.ProgressToken, string, *progressReservation, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if token.IsZero() {
		if !allocate {
			return lsp318.ProgressToken{}, "", nil, fmt.Errorf("%w: partial result progress requires a client-supplied token", ErrInvalidProgressToken)
		}
		token = t.allocateTokenLocked()
	}
	key, err := progressTokenKey(token)
	if err != nil {
		return lsp318.ProgressToken{}, "", nil, err
	}
	if _, used := t.active[key]; used {
		return lsp318.ProgressToken{}, "", nil, fmt.Errorf("%w: %s", ErrProgressTokenInUse, key)
	}
	reservation := &progressReservation{}
	t.active[key] = reservation
	return token, key, reservation, nil
}

func (t *progressTracker) release(key string, reservation *progressReservation) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.active[key] == reservation {
		delete(t.active, key)
	}
}

type progressHandle struct {
	token       lsp318.ProgressToken
	session     *Session
	reservation *progressReservation
	key         string
	mu          sync.Mutex
	supported   bool
	ended       bool
}

func (h *progressHandle) tokenValue() lsp318.ProgressToken { return h.token }

func (h *progressHandle) isSupported() bool { return h.supported }

func detachContext(ctx context.Context) context.Context {
	if ctx == nil {
		return context.Background()
	}
	return context.WithoutCancel(ctx)
}

func (s *Session) supportsProgress() bool {
	s.mu.Lock()
	caps := s.clientCaps
	s.mu.Unlock()
	return caps.Window != nil && caps.Window.WorkDoneProgress != nil && *caps.Window.WorkDoneProgress
}

func (s *Session) encodeProgressValue(value any) (lsp318.LSPAny, error) {
	encoded, err := s.encodeValue(value)
	if err != nil {
		return lsp318.LSPAny{}, err
	}
	return protocol.ParseRawValue(encoded)
}

func (s *Session) sendProgressValue(ctx context.Context, token lsp318.ProgressToken, value any) error {
	raw, err := s.encodeProgressValue(value)
	if err != nil {
		return err
	}
	encoded, err := s.encodeValue(lsp318.ProgressParams{Token: token, Value: raw})
	if err != nil {
		return err
	}
	conn := s.connection()
	if conn == nil {
		return ErrClientUnavailable
	}
	return conn.Notify(ctx, lsp318.Progress.Method(), encoded)
}

// WorkDoneProgress reports work-done progress for one token. Report and End
// are serialized, Report after End is rejected, and End emits at most one
// terminal end notification.
type WorkDoneProgress struct {
	handle progressHandle
}

// StartWorkDoneProgress creates a work-done progress stream. A zero token asks
// the server to allocate one and send window/workDoneProgress/create first; a
// client-provided token skips that create request. When the client does not
// advertise window.workDoneProgress the returned handle is a no-op and emits
// nothing on the wire. Kind is set automatically on begin, report and end.
func (s *Session) StartWorkDoneProgress(ctx context.Context, token lsp318.ProgressToken, begin lsp318.WorkDoneProgressBegin) (*WorkDoneProgress, error) {
	if ctx == nil {
		return nil, errors.New("server: nil context")
	}
	progress := &WorkDoneProgress{}
	progress.handle.session = s
	if !s.supportsProgress() {
		if token.IsZero() {
			token = s.progress.allocateToken()
		}
		progress.handle.token = token
		return progress, nil
	}
	created := token.IsZero()
	token, key, reservation, err := s.progress.reserve(token, true)
	if err != nil {
		return nil, err
	}
	progress.handle.token = token
	progress.handle.key = key
	progress.handle.reservation = reservation
	progress.handle.supported = true
	if created {
		if _, err := s.client.Call(ctx, lsp318.WindowWorkDoneProgressCreate, lsp318.WorkDoneProgressCreateParams{Token: token}); err != nil {
			s.progress.release(key, reservation)
			return nil, err
		}
	}
	if err := ctx.Err(); err != nil {
		s.progress.release(key, reservation)
		return nil, err
	}
	begin.Kind = "begin"
	if err := s.sendProgressValue(ctx, token, begin); err != nil {
		s.progress.release(key, reservation)
		return nil, err
	}
	return progress, nil
}

// Token returns the progress token used by this stream.
func (p *WorkDoneProgress) Token() lsp318.ProgressToken {
	if p == nil {
		return lsp318.ProgressToken{}
	}
	return p.handle.tokenValue()
}

// Supported reports whether the client advertised work-done progress support.
func (p *WorkDoneProgress) Supported() bool {
	return p != nil && p.handle.isSupported()
}

// Report emits one report progress notification for the token. The Kind field
// is overwritten with "report".
func (p *WorkDoneProgress) Report(ctx context.Context, report lsp318.WorkDoneProgressReport) error {
	if p == nil {
		return ErrProgressEnded
	}
	if ctx == nil {
		return errors.New("server: nil context")
	}
	handle := &p.handle
	handle.mu.Lock()
	defer handle.mu.Unlock()
	if !handle.supported {
		return nil
	}
	if handle.ended {
		return ErrProgressEnded
	}
	report.Kind = "report"
	return handle.session.sendProgressValue(ctx, handle.token, report)
}

// End emits the single terminal end progress notification and releases the
// token. Calling End again is a no-op. The terminal notification is not
// suppressed by request cancellation so a token still terminates once.
func (p *WorkDoneProgress) End(ctx context.Context, end lsp318.WorkDoneProgressEnd) error {
	if p == nil {
		return nil
	}
	handle := &p.handle
	handle.mu.Lock()
	defer handle.mu.Unlock()
	if !handle.supported {
		handle.ended = true
		return nil
	}
	if handle.ended {
		return nil
	}
	handle.ended = true
	defer handle.session.progress.release(handle.key, handle.reservation)
	end.Kind = "end"
	return handle.session.sendProgressValue(detachContext(ctx), handle.token, end)
}

// PartialResultProgress streams partial result chunks for one token. End
// releases the token without sending a wire notification because LSP partial
// progress has no terminal payload; further reports are rejected.
type PartialResultProgress struct {
	handle progressHandle
}

// StartPartialResultProgress begins partial-result progress on a
// client-supplied token. When the client does not advertise progress support
// the returned handle is a no-op and emits nothing. A supported client
// requires a non-zero token.
func (s *Session) StartPartialResultProgress(token lsp318.ProgressToken) (*PartialResultProgress, error) {
	progress := &PartialResultProgress{}
	progress.handle.session = s
	if !s.supportsProgress() {
		progress.handle.token = token
		return progress, nil
	}
	token, key, reservation, err := s.progress.reserve(token, false)
	if err != nil {
		return nil, err
	}
	progress.handle.token = token
	progress.handle.key = key
	progress.handle.reservation = reservation
	progress.handle.supported = true
	return progress, nil
}

// Token returns the progress token used by this stream.
func (p *PartialResultProgress) Token() lsp318.ProgressToken {
	if p == nil {
		return lsp318.ProgressToken{}
	}
	return p.handle.tokenValue()
}

// Supported reports whether the client advertised progress support.
func (p *PartialResultProgress) Supported() bool {
	return p != nil && p.handle.isSupported()
}

// Report emits one partial result progress notification carrying value.
func (p *PartialResultProgress) Report(ctx context.Context, value any) error {
	if p == nil {
		return ErrProgressEnded
	}
	if ctx == nil {
		return errors.New("server: nil context")
	}
	handle := &p.handle
	handle.mu.Lock()
	defer handle.mu.Unlock()
	if !handle.supported {
		return nil
	}
	if handle.ended {
		return ErrProgressEnded
	}
	return handle.session.sendProgressValue(ctx, handle.token, value)
}

// End terminates the partial-result stream and releases its token exactly
// once. Calling End again is a no-op.
func (p *PartialResultProgress) End(_ context.Context) {
	if p == nil {
		return
	}
	handle := &p.handle
	handle.mu.Lock()
	defer handle.mu.Unlock()
	if handle.ended {
		return
	}
	handle.ended = true
	if handle.supported {
		handle.session.progress.release(handle.key, handle.reservation)
	}
}
