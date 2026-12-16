package document

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"

	"github.com/phillarmonic/parlando-lsp/protocol/lsp318"
)

func newTestStore(t *testing.T, options StoreOptions) (*Store, *bytes.Buffer) {
	t.Helper()
	var logs bytes.Buffer
	if options.Logger == nil {
		options.Logger = slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	}
	store, err := NewStore(options)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	return store, &logs
}

func didOpenParams(uri, text string, version int32) lsp318.DidOpenTextDocumentParams {
	return lsp318.DidOpenTextDocumentParams{
		TextDocument: lsp318.TextDocumentItem{
			URI:        uri,
			LanguageID: lsp318.LanguageKindGo,
			Version:    version,
			Text:       text,
		},
	}
}

func didChangeParams(uri string, version int32, changes ...lsp318.TextDocumentContentChangeEvent) lsp318.DidChangeTextDocumentParams {
	return lsp318.DidChangeTextDocumentParams{
		TextDocument:   lsp318.VersionedTextDocumentIdentifier{URI: uri, Version: version},
		ContentChanges: changes,
	}
}

func wholeChange(text string) lsp318.TextDocumentContentChangeEvent {
	return lsp318.NewTextDocumentContentChangeEventFromTextDocumentContentChangeWholeDocument(
		lsp318.TextDocumentContentChangeWholeDocument{Text: text},
	)
}

func partialChange(r lsp318.Range, text string) lsp318.TextDocumentContentChangeEvent {
	return lsp318.NewTextDocumentContentChangeEventFromTextDocumentContentChangePartial(
		lsp318.TextDocumentContentChangePartial{Range: r, Text: text},
	)
}

func TestStoreDidOpenNormalizesAndReplacesDuplicate(t *testing.T) {
	store, logs := newTestStore(t, StoreOptions{})
	if err := store.DidOpen(didOpenParams("file:///a/%62", "first", 1)); err != nil {
		t.Fatalf("DidOpen: %v", err)
	}
	record, ok := store.Document("file:///a/b")
	if !ok {
		t.Fatal("normalized URI lookup failed")
	}
	if record.URI.String() != "file:///a/b" || record.LanguageID != lsp318.LanguageKindGo || record.Snapshot.Version() != 1 || record.Snapshot.Text() != "first" {
		t.Fatalf("record = %+v", record)
	}

	err := store.DidOpen(didOpenParams("file:///a/b", "second", 2))
	if !errors.Is(err, ErrDuplicateOpen) {
		t.Fatalf("duplicate DidOpen error = %v, want ErrDuplicateOpen", err)
	}
	snapshot, ok := store.Snapshot("file:///a/%62")
	if !ok {
		t.Fatal("duplicate open removed the record")
	}
	if snapshot.Text() != "second" || snapshot.Version() != 2 {
		t.Fatalf("after duplicate open = %q v%d, want second v2", snapshot.Text(), snapshot.Version())
	}
	gotLogs := logs.String()
	for _, want := range []string{"duplicate didOpen", "file:///a/b", "currentVersion=1", "version=2"} {
		if !strings.Contains(gotLogs, want) {
			t.Fatalf("duplicate open log missing %q:\n%s", want, gotLogs)
		}
	}
}

func TestStoreDidChangeAppliesArrayOrderAndAdvancesOnce(t *testing.T) {
	store, _ := newTestStore(t, StoreOptions{Encoding: lsp318.PositionEncodingKindUTF16})
	if err := store.DidOpen(didOpenParams("file:///doc.go", "abcdef", 1)); err != nil {
		t.Fatalf("DidOpen: %v", err)
	}
	changes := []lsp318.TextDocumentContentChangeEvent{
		partialChange(lsp318.Range{Start: pos(0, 1), End: pos(0, 3)}, "XY"), // aXYdef
		wholeChange("aXYdef\n"), // full replacement
		partialChange(lsp318.Range{Start: pos(0, 3), End: pos(0, 4)}, "Z"), // aXYZef\n
		partialChange(lsp318.Range{Start: pos(0, 6), End: pos(0, 6)}, "!"), // insert at end of line
	}
	if err := store.DidChange(didChangeParams("file:///doc.go", 2, changes...)); err != nil {
		t.Fatalf("DidChange: %v", err)
	}
	snapshot, ok := store.Snapshot("file:///doc.go")
	if !ok {
		t.Fatal("document missing after DidChange")
	}
	if snapshot.Version() != 2 || snapshot.Text() != "aXYZef!\n" {
		t.Fatalf("snapshot = %q v%d, want aXYZef!\\n v2", snapshot.Text(), snapshot.Version())
	}
	if snapshot.Lines().LineCount() != 2 {
		t.Fatalf("LineCount = %d, want 2", snapshot.Lines().LineCount())
	}
}

func TestStoreDidChangeClampsCharacterPastLineEnd(t *testing.T) {
	store, _ := newTestStore(t, StoreOptions{Encoding: lsp318.PositionEncodingKindUTF16})
	if err := store.DidOpen(didOpenParams("file:///doc.go", "ab\ncd", 1)); err != nil {
		t.Fatalf("DidOpen: %v", err)
	}
	// Had the change not been applied, "cd" would remain.
	err := store.DidChange(didChangeParams("file:///doc.go", 2,
		partialChange(lsp318.Range{Start: pos(0, 99), End: pos(0, 99)}, "X")))
	if err != nil {
		t.Fatalf("DidChange clamped: %v", err)
	}
	snapshot, _ := store.Snapshot("file:///doc.go")
	if snapshot.Text() != "abX\ncd" {
		t.Fatalf("text = %q, want abX\\ncd", snapshot.Text())
	}
}

func TestStoreDidChangeRejectsInvalidRangeAtomically(t *testing.T) {
	store, logs := newTestStore(t, StoreOptions{})
	if err := store.DidOpen(didOpenParams("file:///doc.go", "abcdef", 3)); err != nil {
		t.Fatalf("DidOpen: %v", err)
	}
	changes := []lsp318.TextDocumentContentChangeEvent{
		partialChange(lsp318.Range{Start: pos(0, 0), End: pos(0, 1)}, "A"),
		partialChange(lsp318.Range{Start: pos(2, 0), End: pos(2, 1)}, "B"),
	}
	err := store.DidChange(didChangeParams("file:///doc.go", 4, changes...))
	if !errors.Is(err, ErrInvalidChange) || !errors.Is(err, ErrInvalidRange) {
		t.Fatalf("DidChange error = %v, want ErrInvalidChange and ErrInvalidRange", err)
	}
	changeErr, ok := errors.AsType[*ChangeError](err)
	if !ok || changeErr.Index != 1 {
		t.Fatalf("change error = %#v, want index 1", err)
	}
	snapshot, _ := store.Snapshot("file:///doc.go")
	if snapshot.Text() != "abcdef" || snapshot.Version() != 3 {
		t.Fatalf("failed change altered snapshot: %q v%d", snapshot.Text(), snapshot.Version())
	}
	gotLogs := logs.String()
	for _, want := range []string{"didChange rejected", "file:///doc.go", "currentVersion=3", "version=4"} {
		if !strings.Contains(gotLogs, want) {
			t.Fatalf("rejected change log missing %q:\n%s", want, gotLogs)
		}
	}
}

func TestStoreDidChangeRejectsInvertedAndSplitRanges(t *testing.T) {
	store, _ := newTestStore(t, StoreOptions{})
	if err := store.DidOpen(didOpenParams("file:///doc.go", "a😀\n", 1)); err != nil {
		t.Fatalf("DidOpen: %v", err)
	}
	cases := []lsp318.Range{
		{Start: pos(0, 2), End: pos(0, 1)},
		{Start: pos(0, 2), End: pos(0, 3)}, // inside surrogate pair
	}
	for _, r := range cases {
		err := store.DidChange(didChangeParams("file:///doc.go", 2, partialChange(r, "x")))
		if !errors.Is(err, ErrInvalidRange) {
			t.Fatalf("range %v error = %v, want ErrInvalidRange", r, err)
		}
		snapshot, _ := store.Snapshot("file:///doc.go")
		if snapshot.Text() != "a😀\n" || snapshot.Version() != 1 {
			t.Fatalf("failed range %v altered snapshot: %q v%d", r, snapshot.Text(), snapshot.Version())
		}
	}
}

func TestStoreDidChangeRejectsNonIncreasingVersion(t *testing.T) {
	store, logs := newTestStore(t, StoreOptions{})
	if err := store.DidOpen(didOpenParams("file:///doc.go", "original", 5)); err != nil {
		t.Fatalf("DidOpen: %v", err)
	}
	for _, version := range []int32{5, 4, 0, -1} {
		err := store.DidChange(didChangeParams("file:///doc.go", version, wholeChange("changed")))
		if !errors.Is(err, ErrStaleVersion) {
			t.Fatalf("version %d error = %v, want ErrStaleVersion", version, err)
		}
		snapshot, _ := store.Snapshot("file:///doc.go")
		if snapshot.Text() != "original" || snapshot.Version() != 5 {
			t.Fatalf("stale version %d altered snapshot: %q v%d", version, snapshot.Text(), snapshot.Version())
		}
	}
	gotLogs := logs.String()
	if !strings.Contains(gotLogs, "didChange version did not increase") || !strings.Contains(gotLogs, "currentVersion=5") {
		t.Fatalf("stale version logs missing details:\n%s", gotLogs)
	}
}

func TestStoreUnopenedChangeAndCloseLoggedAndIgnored(t *testing.T) {
	store, logs := newTestStore(t, StoreOptions{})
	err := store.DidChange(didChangeParams("file:///missing.go", 2, wholeChange("x")))
	if !errors.Is(err, ErrDocumentNotOpen) {
		t.Fatalf("DidChange unopened error = %v", err)
	}
	if _, ok := store.Snapshot("file:///missing.go"); ok {
		t.Fatal("DidChange created an unopened document")
	}
	err = store.DidClose(lsp318.DidCloseTextDocumentParams{
		TextDocument: lsp318.TextDocumentIdentifier{URI: "file:///missing.go"},
	})
	if !errors.Is(err, ErrDocumentNotOpen) {
		t.Fatalf("DidClose unopened error = %v", err)
	}
	gotLogs := logs.String()
	for _, want := range []string{"didChange for unopened document", "didClose for unopened document", "file:///missing.go", "version=2"} {
		if !strings.Contains(gotLogs, want) {
			t.Fatalf("unopened log missing %q:\n%s", want, gotLogs)
		}
	}
}

func TestStoreDidCloseRemovesRecordAndKeepsOldSnapshotReadable(t *testing.T) {
	store, _ := newTestStore(t, StoreOptions{})
	if err := store.DidOpen(didOpenParams("file:///doc.go", "hello", 1)); err != nil {
		t.Fatalf("DidOpen: %v", err)
	}
	held, ok := store.Snapshot("file:///doc.go")
	if !ok {
		t.Fatal("snapshot missing before close")
	}
	if err := store.DidChange(didChangeParams("file:///doc.go", 2, wholeChange("hello world"))); err != nil {
		t.Fatalf("DidChange: %v", err)
	}
	if err := store.DidClose(lsp318.DidCloseTextDocumentParams{
		TextDocument: lsp318.TextDocumentIdentifier{URI: "file:///doc.go"},
	}); err != nil {
		t.Fatalf("DidClose: %v", err)
	}
	if _, ok := store.Snapshot("file:///doc.go"); ok {
		t.Fatal("document still open after DidClose")
	}
	if held.Text() != "hello" || held.Version() != 1 {
		t.Fatalf("held snapshot changed after close and update: %q v%d", held.Text(), held.Version())
	}

	// Version may restart after close and reopen.
	if err := store.DidOpen(didOpenParams("file:///doc.go", "reopened", 1)); err != nil {
		t.Fatalf("reopen DidOpen: %v", err)
	}
	snapshot, _ := store.Snapshot("file:///doc.go")
	if snapshot.Text() != "reopened" || snapshot.Version() != 1 {
		t.Fatalf("reopened snapshot = %q v%d", snapshot.Text(), snapshot.Version())
	}
}

func TestStoreDidSaveRequiresRegistrationAndPreservesVersion(t *testing.T) {
	store, logs := newTestStore(t, StoreOptions{})
	if err := store.DidOpen(didOpenParams("file:///doc.go", "hello", 2)); err != nil {
		t.Fatalf("DidOpen: %v", err)
	}
	saveText := "saved text"
	err := store.DidSave(context.Background(), lsp318.DidSaveTextDocumentParams{
		TextDocument: lsp318.TextDocumentIdentifier{URI: "file:///doc.go"},
		Text:         &saveText,
	})
	if !errors.Is(err, ErrSaveNotRegistered) {
		t.Fatalf("unregistered DidSave error = %v", err)
	}
	snapshot, _ := store.Snapshot("file:///doc.go")
	if snapshot.Text() != "hello" || snapshot.Version() != 2 {
		t.Fatalf("unregistered save changed snapshot: %q v%d", snapshot.Text(), snapshot.Version())
	}
	if !strings.Contains(logs.String(), "didSave is not registered") {
		t.Fatalf("missing unregistered save log:\n%s", logs.String())
	}

	var received []*Snapshot
	store, _ = newTestStore(t, StoreOptions{
		SaveNotifications: true,
		SaveHandler: func(_ context.Context, snapshot *Snapshot) {
			received = append(received, snapshot)
		},
	})
	if err := store.DidOpen(didOpenParams("file:///doc.go", "hello", 2)); err != nil {
		t.Fatalf("DidOpen: %v", err)
	}
	if err := store.DidSave(context.Background(), lsp318.DidSaveTextDocumentParams{
		TextDocument: lsp318.TextDocumentIdentifier{URI: "file:///doc.go"},
		Text:         &saveText,
	}); err != nil {
		t.Fatalf("DidSave: %v", err)
	}
	snapshot, _ = store.Snapshot("file:///doc.go")
	if snapshot.Text() != "saved text" || snapshot.Version() != 2 {
		t.Fatalf("saved snapshot = %q v%d, want saved text v2", snapshot.Text(), snapshot.Version())
	}
	if len(received) != 1 || received[0].Text() != "saved text" || received[0].Version() != 2 {
		t.Fatalf("save handler received %#v", received)
	}
}

func TestStoreWillSaveHooks(t *testing.T) {
	store, _ := newTestStore(t, StoreOptions{})
	if err := store.WillSave(context.Background(), lsp318.WillSaveTextDocumentParams{
		TextDocument: lsp318.TextDocumentIdentifier{URI: "file:///missing.go"},
		Reason:       lsp318.TextDocumentSaveReasonManual,
	}); err != nil {
		t.Fatalf("unregistered WillSave did not return nil: %v", err)
	}
	edits, err := store.WillSaveWaitUntil(context.Background(), lsp318.WillSaveTextDocumentParams{
		TextDocument: lsp318.TextDocumentIdentifier{URI: "file:///missing.go"},
		Reason:       lsp318.TextDocumentSaveReasonManual,
	})
	if err != nil {
		t.Fatalf("unregistered WillSaveWaitUntil: %v", err)
	}
	if edits == nil || len(edits) != 0 {
		t.Fatalf("unregistered WillSaveWaitUntil edits = %#v, want empty non-nil", edits)
	}

	var willSaveReason lsp318.TextDocumentSaveReason
	var waitUntilSnapshot *Snapshot
	store, _ = newTestStore(t, StoreOptions{
		WillSaveHandler: func(_ context.Context, snapshot *Snapshot, reason lsp318.TextDocumentSaveReason) error {
			if snapshot.Text() != "hello" {
				t.Errorf("WillSave snapshot text = %q", snapshot.Text())
			}
			willSaveReason = reason
			return nil
		},
		WillSaveWaitUntilHandler: func(_ context.Context, snapshot *Snapshot, reason lsp318.TextDocumentSaveReason) ([]lsp318.TextEdit, error) {
			waitUntilSnapshot = snapshot
			if reason != lsp318.TextDocumentSaveReasonFocusOut {
				t.Errorf("waitUntil reason = %v", reason)
			}
			return []lsp318.TextEdit{{
				Range:   lsp318.Range{Start: pos(0, 0), End: pos(0, 0)},
				NewText: "// header\n",
			}}, nil
		},
	})
	if openErr := store.DidOpen(didOpenParams("file:///doc.go", "hello", 1)); openErr != nil {
		t.Fatalf("DidOpen: %v", openErr)
	}
	if willSaveErr := store.WillSave(context.Background(), lsp318.WillSaveTextDocumentParams{
		TextDocument: lsp318.TextDocumentIdentifier{URI: "file:///doc.go"},
		Reason:       lsp318.TextDocumentSaveReasonManual,
	}); willSaveErr != nil {
		t.Fatalf("WillSave: %v", willSaveErr)
	}
	if willSaveReason != lsp318.TextDocumentSaveReasonManual {
		t.Fatalf("WillSave reason = %v", willSaveReason)
	}
	edits, err = store.WillSaveWaitUntil(context.Background(), lsp318.WillSaveTextDocumentParams{
		TextDocument: lsp318.TextDocumentIdentifier{URI: "file:///doc.go"},
		Reason:       lsp318.TextDocumentSaveReasonFocusOut,
	})
	if err != nil {
		t.Fatalf("WillSaveWaitUntil: %v", err)
	}
	if len(edits) != 1 || edits[0].NewText != "// header\n" || waitUntilSnapshot.Version() != 1 {
		t.Fatalf("WillSaveWaitUntil edits = %#v, snapshot = %#v", edits, waitUntilSnapshot)
	}
	if err := store.WillSave(context.Background(), lsp318.WillSaveTextDocumentParams{
		TextDocument: lsp318.TextDocumentIdentifier{URI: "file:///missing.go"},
		Reason:       lsp318.TextDocumentSaveReasonManual,
	}); !errors.Is(err, ErrDocumentNotOpen) {
		t.Fatalf("registered WillSave unopened error = %v", err)
	}
}

func TestStoreWillSaveWaitUntilNilHandlerResultIsEmptySlice(t *testing.T) {
	store, _ := newTestStore(t, StoreOptions{
		WillSaveWaitUntilHandler: func(context.Context, *Snapshot, lsp318.TextDocumentSaveReason) ([]lsp318.TextEdit, error) {
			return nil, nil
		},
	})
	if err := store.DidOpen(didOpenParams("file:///doc.go", "x", 1)); err != nil {
		t.Fatalf("DidOpen: %v", err)
	}
	edits, err := store.WillSaveWaitUntil(context.Background(), lsp318.WillSaveTextDocumentParams{
		TextDocument: lsp318.TextDocumentIdentifier{URI: "file:///doc.go"},
		Reason:       lsp318.TextDocumentSaveReasonManual,
	})
	if err != nil || edits == nil || len(edits) != 0 {
		t.Fatalf("WillSaveWaitUntil = %#v, %v, want empty non-nil", edits, err)
	}
}

func TestStoreConcurrentSnapshotsAndChanges(t *testing.T) {
	store, _ := newTestStore(t, StoreOptions{})
	if err := store.DidOpen(didOpenParams("file:///doc.go", "start", 1)); err != nil {
		t.Fatalf("DidOpen: %v", err)
	}
	var wg sync.WaitGroup
	for worker := range 4 {
		wg.Go(func() {
			for i := range 25 {
				snapshot, ok := store.Snapshot("file:///doc.go")
				if !ok {
					t.Errorf("snapshot disappeared")
					return
				}
				if snapshot.Text() == "" {
					t.Errorf("empty snapshot")
				}
				version := int32(2 + worker*25 + i)
				_ = store.DidChange(didChangeParams("file:///doc.go", version, wholeChange("value")))
			}
		})
	}
	wg.Wait()
	snapshot, ok := store.Snapshot("file:///doc.go")
	if !ok || snapshot.Version() < 2 {
		t.Fatalf("final snapshot = %#v, ok=%v", snapshot, ok)
	}
}
