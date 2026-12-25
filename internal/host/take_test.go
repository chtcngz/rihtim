package host

import (
	"testing"
	"time"
)

// The real computer's figures have to make sense; the second reading has rates and the cached name.
func TestTake(t *testing.T) {
	first, err := Take(t.Context(), false)
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Processes) != 0 {
		t.Error("processes that were not asked for")
	}
	time.Sleep(50 * time.Millisecond)
	s, err := Take(t.Context(), true)
	if err != nil {
		t.Fatal(err)
	}
	if s.MemTotal == 0 || s.MemUsed == 0 || s.MemUsed > s.MemTotal {
		t.Errorf("memory %d of %d", s.MemUsed, s.MemTotal)
	}
	if s.CPU < 0 || s.CPU > 100 || len(s.PerCore) == 0 || s.Info.Threads < s.Info.Cores {
		t.Errorf("CPU %v of %v, %+v", s.CPU, s.PerCore, s.Info)
	}
	if s.Info.Name != first.Info.Name || s.Info.Uptime < first.Info.Uptime {
		t.Errorf("%+v, then %+v", first.Info, s.Info)
	}
	if s.NetRx < 0 || s.NetTx < 0 {
		t.Errorf("network %v %v", s.NetRx, s.NetTx)
	}
	if n := len(s.Processes); n == 0 || n > 10 {
		t.Fatalf("%d processes", n)
	}
	for i, p := range s.Processes[1:] {
		if p.Memory > s.Processes[i].Memory {
			t.Errorf("not by memory: %+v before %+v", s.Processes[i], p)
		}
	}
	for _, d := range s.Disks {
		if d.Total == 0 || d.Used > d.Total {
			t.Errorf("disk %+v", d)
		}
	}
}
