package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/phillarmonic/parlando-lsp/bench"
)

func TestRenderReportNamesCorpusCommitMachineAndRepetitions(t *testing.T) {
	meta := metadata{
		Corpus:            bench.CorpusName,
		CorpusDescription: bench.CorpusDescription,
		Commit:            "0123456789abcdef0123456789abcdef01234567",
		Worktree:          "clean",
		Machine:           "bench-host (darwin/arm64, 8 logical CPUs, go1.27.5)",
		Repetitions:       3,
		Benchtime:         "200ms",
		Command:           "go test -run=^$ -bench=. -benchmem -count=3 -benchtime=200ms ./bench/...",
		GeneratedUTC:      "2026-12-15T17:00:00Z",
	}
	report := renderReport(meta, "BenchmarkFrameReader-8 100 123 ns/op\nPASS\n")
	for _, want := range []string{
		"corpus: parlando-bench-v1",
		"commit: 0123456789abcdef0123456789abcdef01234567",
		"machine: bench-host (darwin/arm64, 8 logical CPUs, go1.27.5)",
		"repetitions: 3",
		"BenchmarkFrameReader-8 100 123 ns/op",
	} {
		if !strings.Contains(report, want) {
			t.Fatalf("report does not contain %q:\n%s", want, report)
		}
	}
}

func TestRunRejectsNonPositiveCount(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run([]string{"-count", "0"}, &stdout, &stderr); code != 2 {
		t.Fatalf("run exit = %d, want 2; stderr = %s", code, stderr.String())
	}
	if !strings.Contains(stderr.String(), "count must be at least 1") {
		t.Fatalf("stderr = %q, want count error", stderr.String())
	}
}
