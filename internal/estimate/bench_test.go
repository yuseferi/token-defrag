package estimate

import (
	"testing"

	"github.com/yuseferi/token-defrag/internal/rules"
	"github.com/yuseferi/token-defrag/internal/synth"
)

func BenchmarkEstimateSyntheticCorpus(b *testing.B) {
	root := b.TempDir()
	if _, err := synth.Generate(root, 42, synth.Workloads()); err != nil {
		b.Fatal(err)
	}
	prices := testPricesForFixture(b)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := Run(Options{Root: root, Provider: "anthropic", Prices: prices, Rules: rules.DefaultConfig()}); err != nil {
			b.Fatal(err)
		}
	}
}
