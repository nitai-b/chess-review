package main

import (
	"context"
	"os"
	"strconv"
	"strings"
	"time"
)

// idle watches the CPU for two seconds and reports whether it is mostly free.
// Low-priority work does not count as use. Where /proc is missing it says yes.
func idle(ctx context.Context) bool {
	busy1, total1, ok1 := cpuTimes()
	select {
	case <-ctx.Done():
		return false
	case <-time.After(2 * time.Second):
	}
	busy2, total2, ok2 := cpuTimes()
	if !ok1 || !ok2 || total2 <= total1 {
		return true
	}
	return float64(busy2-busy1)/float64(total2-total1) < 0.3
}

func cpuTimes() (busy, total uint64, ok bool) {
	raw, err := os.ReadFile("/proc/stat")
	if err != nil {
		return 0, 0, false
	}
	return parseCPU(string(raw))
}

// parseCPU reads the first line: user nice system idle iowait irq softirq steal.
func parseCPU(stat string) (busy, total uint64, ok bool) {
	line, _, _ := strings.Cut(stat, "\n")
	f := strings.Fields(line)
	if len(f) < 9 || f[0] != "cpu" {
		return 0, 0, false
	}
	for i, s := range f[1:9] {
		n, err := strconv.ParseUint(s, 10, 64)
		if err != nil {
			return 0, 0, false
		}
		total += n
		if i != 1 && i != 3 && i != 4 {
			busy += n
		}
	}
	return busy, total, true
}
