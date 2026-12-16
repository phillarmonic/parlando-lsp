package bench_test

import (
	"strings"
	"testing"

	"github.com/phillarmonic/parlando-lsp/bench"
	"github.com/phillarmonic/parlando-lsp/document"
	"github.com/phillarmonic/parlando-lsp/protocol/lsp318"
)

func benchmarkSnapshot(b *testing.B, encoding lsp318.PositionEncodingKind) *document.Snapshot {
	b.Helper()
	uri, err := document.ParseURI("file:///workspace/bench.tiny")
	if err != nil {
		b.Fatalf("ParseURI: %v", err)
	}
	snapshot, err := document.NewSnapshot(uri, 1, bench.Corpus(), encoding)
	if err != nil {
		b.Fatalf("NewSnapshot: %v", err)
	}
	return snapshot
}

func BenchmarkPositionConversion(b *testing.B) {
	text := bench.Corpus()
	offset := strings.Index(text, "😀") + len("😀")
	if offset < len("😀") {
		b.Fatal("corpus does not contain the astral marker")
	}
	for _, encoding := range []lsp318.PositionEncodingKind{
		lsp318.PositionEncodingKindUTF16,
		lsp318.PositionEncodingKindUTF8,
		lsp318.PositionEncodingKindUTF32,
	} {
		b.Run(string(encoding), func(b *testing.B) {
			snapshot := benchmarkSnapshot(b, encoding)
			position, err := snapshot.PositionAt(offset)
			if err != nil {
				b.Fatalf("PositionAt(%d): %v", offset, err)
			}
			b.Run("PositionAt", func(b *testing.B) {
				b.ReportAllocs()
				for b.Loop() {
					if _, err := snapshot.PositionAt(offset); err != nil {
						b.Fatalf("PositionAt: %v", err)
					}
				}
			})
			b.Run("OffsetAt", func(b *testing.B) {
				b.ReportAllocs()
				for b.Loop() {
					if _, err := snapshot.OffsetAt(position); err != nil {
						b.Fatalf("OffsetAt: %v", err)
					}
				}
			})
		})
	}
}

func BenchmarkTextEditApplication(b *testing.B) {
	snapshot := benchmarkSnapshot(b, lsp318.PositionEncodingKindUTF16)
	text := snapshot.Text()
	edits := make([]lsp318.TextEdit, 0, 3)
	for _, replacement := range []struct {
		old, new string
	}{
		{"handler", "handlerRenamed"},
		{"café", "cafe"},
		{"return", "yield"},
	} {
		start := strings.Index(text, replacement.old)
		if start < 0 {
			b.Fatalf("corpus does not contain %q", replacement.old)
		}
		startPos, err := snapshot.PositionAt(start)
		if err != nil {
			b.Fatalf("PositionAt(start): %v", err)
		}
		endPos, err := snapshot.PositionAt(start + len(replacement.old))
		if err != nil {
			b.Fatalf("PositionAt(end): %v", err)
		}
		edits = append(edits, lsp318.TextEdit{
			Range:   lsp318.Range{Start: startPos, End: endPos},
			NewText: replacement.new,
		})
	}
	if _, err := document.ApplyTextEdits(snapshot, edits); err != nil {
		b.Fatalf("ApplyTextEdits setup: %v", err)
	}
	b.SetBytes(int64(len(text)))
	b.ReportAllocs()
	for b.Loop() {
		if _, err := document.ApplyTextEdits(snapshot, edits); err != nil {
			b.Fatalf("ApplyTextEdits: %v", err)
		}
	}
}
