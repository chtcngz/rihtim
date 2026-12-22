package natsstudio

import (
	"context"
	"os"
	"runtime"
	"testing"
	"time"

	"github.com/shirou/gopsutil/v4/process"
)

// Optional measurements run against the same isolated fixture as the
// correctness suite, with the server running in a separate process.
func measureStudio(t *testing.T, port int) {
	t.Helper()
	p, e := process.NewProcess(int32(os.Getpid()))
	if e != nil {
		t.Fatal(e)
	}
	sample := func() (uint64, float64, int, uint64) {
		runtime.GC()
		var mem runtime.MemStats
		runtime.ReadMemStats(&mem)
		rss, e := p.MemoryInfo()
		if e != nil {
			t.Fatal(e)
		}
		cpu, e := p.Times()
		if e != nil {
			t.Fatal(e)
		}
		return rss.RSS, cpu.User + cpu.System, runtime.NumGoroutine(), mem.HeapAlloc
	}
	var m Manager
	defer m.Close("")
	open := func() Connection {
		s, e := m.Open(context.Background(), Profile{Host: "127.0.0.1", Port: port})
		if e != nil {
			t.Fatal(e)
		}
		return s
	}
	s := open()
	before, cpu, g, heap := sample()
	time.Sleep(time.Second)
	_, idle, _, _ := sample()
	start := time.Now()
	for i := 0; i < 100; i++ {
		r, e := m.Run(s.ID, Command{Op: "streams"})
		if e != nil || r.Inventory.Status != "ok" || len(r.Inventory.Streams) != 261 {
			t.Fatal(i, e)
		}
	}
	duration := time.Since(start)
	_, load, _, _ := sample()
	for i := 0; i < 100; i++ {
		m.Close(s.ID)
		s = open()
	}
	time.Sleep(200 * time.Millisecond)
	after, _, ng, h := sample()
	t.Logf("100 persistent reads: mean %v, CPU %.3fs (idle 1s %.3fs). After 100 reconnects RSS %d -> %d, heap %d -> %d, goroutines %d -> %d", duration/100, load-idle, idle-cpu, before, after, heap, h, g, ng)
	if ng > g+3 {
		t.Fatal("goroutines did not settle")
	}
}
