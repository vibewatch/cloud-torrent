package server

import (
	"context"
	"log"
	"runtime"
	"runtime/metrics"
	"time"

	"github.com/shirou/gopsutil/v4/cpu"
	"github.com/shirou/gopsutil/v4/disk"
	"github.com/shirou/gopsutil/v4/mem"
)

type stats struct {
	Set         bool    `json:"set"`
	CPU         float64 `json:"cpu"`
	DiskUsed    uint64  `json:"diskUsed"`
	DiskTotal   uint64  `json:"diskTotal"`
	DiskFree    uint64  `json:"diskFree"`
	MemoryUsed  uint64  `json:"memoryUsed"`
	MemoryTotal uint64  `json:"memoryTotal"`
	GoMemory    uint64  `json:"goMemory"`
	GoRoutines  int     `json:"goRoutines"`
}

func (s *Server) collectStats(ctx context.Context) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	memory := []metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}}
	for {
		var result stats
		if values, err := cpu.PercentWithContext(ctx, 0, false); err == nil && len(values) == 1 {
			result.CPU = values[0]
		}
		if value, err := disk.UsageWithContext(ctx, s.engine.Config().DownloadDirectory); err == nil {
			result.DiskUsed, result.DiskTotal = value.Used, value.Total
			result.DiskFree = value.Free
			s.checkLowDiskNotification(int64(value.Free), s.engine.Config().DownloadDirectory)
		} else if ctx.Err() == nil {
			log.Printf("Disk statistics: %v", err)
		}
		if value, err := mem.VirtualMemoryWithContext(ctx); err == nil {
			result.MemoryUsed, result.MemoryTotal = value.Used, value.Total
		}
		metrics.Read(memory)
		result.GoMemory = memory[0].Value.Uint64()
		result.GoRoutines = runtime.NumGoroutine()
		result.Set = true
		s.statsMu.Lock()
		s.system = result
		s.statsMu.Unlock()
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
