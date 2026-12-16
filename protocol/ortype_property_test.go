package protocol_test

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"math"
	"math/rand/v2"
	"reflect"
	"strings"
	"testing"

	"github.com/phillarmonic/parlando-lsp/protocol/lsp317"
)

func seededStrings(rng *rand.Rand, count int) []string {
	corpus := propertyStrings()
	out := make([]string, 0, count)
	for range count {
		var b strings.Builder
		for range 1 + rng.IntN(4) {
			b.WriteString(corpus[rng.IntN(len(corpus))])
		}
		out = append(out, b.String())
	}
	return out
}

func checkOrRoundTrip[T any](t *testing.T, label string, value T, decode func([]byte) (T, error)) {
	t.Helper()
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("%s: Marshal: %v", label, err)
	}
	if !jsontext.Value(encoded).IsValid() {
		t.Fatalf("%s: Marshal produced invalid JSON: %s", label, encoded)
	}
	decoded, err := decode(encoded)
	if err != nil {
		t.Fatalf("%s: Unmarshal(%s): %v", label, encoded, err)
	}
	if !reflect.DeepEqual(decoded, value) {
		t.Fatalf("%s: round trip = %#v, want %#v (JSON %s)", label, decoded, value, encoded)
	}
}

func TestOrTypePropertyRoundTripsSeededCorpus(t *testing.T) {
	rng := rand.New(rand.NewPCG(20261215, 0x0a7e))
	values := seededStrings(rng, 64)

	int32s := []int32{0, 1, -1, math.MinInt32, math.MaxInt32}
	for range 32 {
		int32s = append(int32s, int32(rng.Uint64()))
	}

	for i, s := range values {
		label := func(kind string) string {
			return fmt.Sprintf("%s seed %d value %q", kind, i, s)
		}

		// Protocol-level sampleOr: object shapes, enum, integer, array and
		// null arms decoded through ResolveVariant.
		sampleVariants := []any{
			alpha{Kind: "alpha", Name: s},
			beta{Kind: "beta", Value: 0},
			sampleEnum(s),
			int(int32s[i%len(int32s)]),
			[]string{s, values[(i+1)%len(values)]},
			nullArm{},
		}
		for _, variant := range sampleVariants {
			value := sampleOr{Value: variant}
			checkOrRoundTrip(t, label("sampleOr"), value, func(b []byte) (sampleOr, error) {
				var out sampleOr
				return out, json.Unmarshal(b, &out)
			})
		}

		// ProgressToken: int32 and string arms.
		for _, n := range int32s {
			value := lsp317.NewProgressTokenFromInt32(n)
			checkOrRoundTrip(t, label("ProgressToken(int32)"), value, func(b []byte) (lsp317.ProgressToken, error) {
				var out lsp317.ProgressToken
				return out, json.Unmarshal(b, &out)
			})
		}
		checkOrRoundTrip(t, label("ProgressToken(string)"), lsp317.NewProgressTokenFromString(s), func(b []byte) (lsp317.ProgressToken, error) {
			var out lsp317.ProgressToken
			return out, json.Unmarshal(b, &out)
		})

		// MarkedString: string and language-tagged object arms.
		checkOrRoundTrip(t, label("MarkedString(string)"), lsp317.NewMarkedStringFromString(s), func(b []byte) (lsp317.MarkedString, error) { //nolint:staticcheck // legacy 3.17 or-type still round-trips.
			var out lsp317.MarkedString //nolint:staticcheck // legacy 3.17 or-type still round-trips.
			return out, json.Unmarshal(b, &out)
		})
		checkOrRoundTrip(t, label("MarkedString(language)"), lsp317.NewMarkedStringFromMarkedStringLiteral1(lsp317.MarkedStringLiteral1{
			Language: s,
			Value:    values[(i+1)%len(values)],
		}), func(b []byte) (lsp317.MarkedString, error) { //nolint:staticcheck // legacy 3.17 or-type still round-trips.
			var out lsp317.MarkedString //nolint:staticcheck // legacy 3.17 or-type still round-trips.
			return out, json.Unmarshal(b, &out)
		})

		// TextDocumentFilter: three object-shape arms, each identified by
		// which member is required. Only the required member is set so each
		// value resolves uniquely.
		checkOrRoundTrip(t, label("TextDocumentFilter(language)"), lsp317.NewTextDocumentFilterFromTextDocumentFilterLiteral1(lsp317.TextDocumentFilterLiteral1{
			Language: s,
		}), func(b []byte) (lsp317.TextDocumentFilter, error) {
			var out lsp317.TextDocumentFilter
			return out, json.Unmarshal(b, &out)
		})
		checkOrRoundTrip(t, label("TextDocumentFilter(scheme)"), lsp317.NewTextDocumentFilterFromTextDocumentFilterLiteral2(lsp317.TextDocumentFilterLiteral2{
			Scheme: s,
		}), func(b []byte) (lsp317.TextDocumentFilter, error) {
			var out lsp317.TextDocumentFilter
			return out, json.Unmarshal(b, &out)
		})
		checkOrRoundTrip(t, label("TextDocumentFilter(pattern)"), lsp317.NewTextDocumentFilterFromTextDocumentFilterLiteral3(lsp317.TextDocumentFilterLiteral3{
			Pattern: s,
		}), func(b []byte) (lsp317.TextDocumentFilter, error) {
			var out lsp317.TextDocumentFilter
			return out, json.Unmarshal(b, &out)
		})

		// DocumentFilter: nested or-type and notebook-cell arm.
		checkOrRoundTrip(t, label("DocumentFilter(text)"), lsp317.NewDocumentFilterFromTextDocumentFilter(
			lsp317.NewTextDocumentFilterFromTextDocumentFilterLiteral1(lsp317.TextDocumentFilterLiteral1{Language: s}),
		), func(b []byte) (lsp317.DocumentFilter, error) {
			var out lsp317.DocumentFilter
			return out, json.Unmarshal(b, &out)
		})
		language := s
		checkOrRoundTrip(t, label("DocumentFilter(notebook)"), lsp317.NewDocumentFilterFromNotebookCellTextDocumentFilter(lsp317.NotebookCellTextDocumentFilter{
			Notebook: lsp317.NewNotebookCellTextDocumentFilterNotebookFromString(s),
			Language: &language,
		}), func(b []byte) (lsp317.DocumentFilter, error) {
			var out lsp317.DocumentFilter
			return out, json.Unmarshal(b, &out)
		})

		// DiagnosticCode: integer and string arms.
		for _, n := range int32s {
			value := lsp317.NewDiagnosticCodeFromInt32(n)
			checkOrRoundTrip(t, label("DiagnosticCode(int32)"), value, func(b []byte) (lsp317.DiagnosticCode, error) {
				var out lsp317.DiagnosticCode
				return out, json.Unmarshal(b, &out)
			})
		}
		checkOrRoundTrip(t, label("DiagnosticCode(string)"), lsp317.NewDiagnosticCodeFromString(s), func(b []byte) (lsp317.DiagnosticCode, error) {
			var out lsp317.DiagnosticCode
			return out, json.Unmarshal(b, &out)
		})

		// InlayHintLabel: string and array-of-parts arms.
		checkOrRoundTrip(t, label("InlayHintLabel(string)"), lsp317.NewInlayHintLabelFromString(s), func(b []byte) (lsp317.InlayHintLabel, error) {
			var out lsp317.InlayHintLabel
			return out, json.Unmarshal(b, &out)
		})
		checkOrRoundTrip(t, label("InlayHintLabel(parts)"), lsp317.NewInlayHintLabelFromSliceInlayHintLabelPart([]lsp317.InlayHintLabelPart{
			{Value: s},
			{Value: values[(i+2)%len(values)]},
		}), func(b []byte) (lsp317.InlayHintLabel, error) {
			var out lsp317.InlayHintLabel
			return out, json.Unmarshal(b, &out)
		})

		// HoverContents: three arms including a nested or-type array.
		checkOrRoundTrip(t, label("HoverContents(markup)"), lsp317.NewHoverContentsFromMarkupContent(lsp317.MarkupContent{
			Kind:  lsp317.MarkupKindMarkdown,
			Value: s,
		}), func(b []byte) (lsp317.HoverContents, error) {
			var out lsp317.HoverContents
			return out, json.Unmarshal(b, &out)
		})
		checkOrRoundTrip(t, label("HoverContents(marked)"), lsp317.NewHoverContentsFromMarkedString(lsp317.NewMarkedStringFromString(s)), func(b []byte) (lsp317.HoverContents, error) {
			var out lsp317.HoverContents
			return out, json.Unmarshal(b, &out)
		})
		checkOrRoundTrip(t, label("HoverContents(marked-list)"), lsp317.NewHoverContentsFromSliceMarkedString([]lsp317.MarkedString{ //nolint:staticcheck // legacy 3.17 or-type still round-trips.
			lsp317.NewMarkedStringFromString(s),
			lsp317.NewMarkedStringFromMarkedStringLiteral1(lsp317.MarkedStringLiteral1{Language: "go", Value: s}),
		}), func(b []byte) (lsp317.HoverContents, error) {
			var out lsp317.HoverContents
			return out, json.Unmarshal(b, &out)
		})
	}
}
