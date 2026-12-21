package docker

import (
	"math"
	"testing"
)

func TestCPUPercent(t *testing.T) {
	prev := CPUSample{Total: 1_000_000_000, System: 100_000_000_000, CPUs: 4}
	// 0.5 s of the container's CPU time in 10 s of the host's (4 CPUs): 5% of the host, 20% of one CPU.
	cur := CPUSample{Total: 1_500_000_000, System: 110_000_000_000, CPUs: 4}
	pct, ok := CPUPercent(prev, cur)
	if !ok || math.Abs(pct-20) > 1e-9 {
		t.Fatalf("CPUPercent = %v, %v; want 20, true", pct, ok)
	}
	for name, c := range map[string][2]CPUSample{
		"first sample":   {{}, cur},
		"counter reset":  {cur, prev},
		"no host change": {cur, cur},
	} {
		if _, ok := CPUPercent(c[0], c[1]); ok {
			t.Errorf("%s: ok, want not ok", name)
		}
	}
	if pct, ok := CPUPercent(prev, CPUSample{Total: prev.Total, System: prev.System + 1}); !ok || pct != 0 {
		t.Errorf("idle container: %v, %v; want 0, true", pct, ok)
	}
}

func TestStatusKey(t *testing.T) {
	for in, want := range map[string]string{
		"Up 3 seconds":                          "",
		"Up 2 hours (healthy)":                  "(healthy)",
		"Up 10 seconds (health: starting)":      "(health: starting)",
		"Exited (1) 3 minutes ago":              "(1)",
		"Restarting (3) Less than a second ago": "(3)",
		"Up 5 minutes (Paused)":                 "(Paused)",
	} {
		if got := statusKey(in); got != want {
			t.Errorf("statusKey(%q) = %q, want %q", in, got, want)
		}
	}
	if statusKey("Up 3 seconds (healthy)") != statusKey("Up 4 minutes (healthy)") {
		t.Error("age changed the key")
	}
}
