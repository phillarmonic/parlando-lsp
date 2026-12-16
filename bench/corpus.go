// Package bench holds the deterministic benchmark corpus and benchmark tests
// for Parlando. It is not part of the public library API.
package bench

import "strings"

const (
	// CorpusName identifies the benchmark corpus recorded in result files.
	CorpusName = "parlando-bench-v1"
	// CorpusDescription describes the inputs measured by the benchmarks.
	CorpusDescription = "repeating synthetic source mixing ASCII, Latin multibyte UTF-8, astral emoji, and LF/CRLF line endings; framing and JSON-RPC benchmarks use representative LSP payloads"
)

// Corpus returns the deterministic text document used by the position and
// edit benchmarks.
func Corpus() string {
	const unit = "func handler café 😀 (x int) string {\n\treturn \"résumé 😀\"\n}\r\n"
	var b strings.Builder
	b.Grow(len(unit) * 12)
	for range 12 {
		b.WriteString(unit)
	}
	return b.String()
}
