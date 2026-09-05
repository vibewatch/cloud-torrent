package server

import (
	"runtime"
	"runtime/metrics"
	"testing"
)

func TestHeapMetricIsAvailable(t *testing.T) {
	memory := []metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}}
	metrics.Read(memory)
	if memory[0].Value.Kind() != metrics.KindUint64 || memory[0].Value.Uint64() == 0 {
		t.Fatal("runtime heap metric is unavailable")
	}
}

func BenchmarkHeapSampling(b *testing.B) {
	b.Run("ReadMemStats", func(b *testing.B) {
		var memory runtime.MemStats
		b.ReportAllocs()
		for b.Loop() {
			runtime.ReadMemStats(&memory)
		}
	})
	b.Run("RuntimeMetrics", func(b *testing.B) {
		memory := []metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}}
		b.ReportAllocs()
		for b.Loop() {
			metrics.Read(memory)
		}
	})
}
