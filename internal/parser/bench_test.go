package parser

import (
	"testing"

	"github.com/Hentyphoon/bw-analyzer-cli/internal/analyze"
)

// BenchmarkParseSample measures decoding the 21-minute screp sample replay,
// the parse stage of one ingest worker. It skips when the sample is absent.
func BenchmarkParseSample(b *testing.B) {
	data := readSample(b)
	b.SetBytes(int64(len(data)))
	b.ReportAllocs()
	for b.Loop() {
		if _, err := (Screp{}).Parse(data); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkParseAndAnalyzeSample measures parse plus analysis of the same
// replay, the CPU work an ingest worker does before it writes.
func BenchmarkParseAndAnalyzeSample(b *testing.B) {
	data := readSample(b)
	b.ReportAllocs()
	for b.Loop() {
		r, err := (Screp{}).Parse(data)
		if err != nil {
			b.Fatal(err)
		}
		if _, err := analyze.Analyze(r); err != nil {
			b.Fatal(err)
		}
	}
}
