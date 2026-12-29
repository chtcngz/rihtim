package docker

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// slowEngine is an engine with one running container that answers all but what hangs says.
func slowEngine(t *testing.T, hangs func(*http.Request) bool) (*StatsCollector, *atomic.Int32) {
	t.Helper()
	var dfReads atomic.Int32
	free := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/system/df") {
			dfReads.Add(1)
		}
		if hangs(r) {
			select {
			case <-r.Context().Done():
			case <-free:
			}
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch p := r.URL.Path; {
		case strings.HasSuffix(p, "/containers/json"):
			_, _ = w.Write([]byte(`[{"Id":"abc123456789","Names":["/shop-db-1"],"Image":"postgres:16","State":"running","Status":"Up 1 minute","SizeRw":7}]`))
		case strings.HasSuffix(p, "/stats"):
			_, _ = w.Write([]byte(`{"memory_stats":{"usage":50000000,"limit":100000000},"pids_stats":{"current":3}}`))
		case strings.HasSuffix(p, "/system/df"):
			_, _ = w.Write([]byte(`{"LayersSize":1000,"Images":[{"Id":"sha256:1","Size":1000}]}`))
		default:
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	t.Cleanup(srv.Close)
	t.Cleanup(func() { close(free) })
	mgr := NewContextManager(filepath.Join(t.TempDir(), "contexts.json"))
	c, err := mgr.Upsert(DockerContext{Name: "Slow", Host: "tcp://" + strings.TrimPrefix(srv.URL, "http://"), Type: ContextTCP})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.Switch(c.ID); err != nil {
		t.Fatal(err)
	}
	wait, size := dfWait, sizeWait
	dfWait, sizeWait = 50*time.Millisecond, 300*time.Millisecond
	t.Cleanup(func() { dfWait, sizeWait = wait, size })
	return NewStatsCollector(mgr, time.Millisecond), &dfReads
}

// Measuring the disk took the whole pass, and every next one: the CPU and memory never came.
func TestSlowDiskUsageLeavesTheStats(t *testing.T) {
	var slow atomic.Bool
	slow.Store(true)
	sc, dfReads := slowEngine(t, func(r *http.Request) bool { return slow.Load() && strings.HasSuffix(r.URL.Path, "/system/df") })
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	for range 3 {
		began := time.Now()
		sc.collectOnce(ctx)
		if took := time.Since(began); took > 5*time.Second {
			t.Fatalf("the pass took %s", took)
		}
		if snap := sc.Latest(); snap.Error != "" || len(snap.Stats) != 1 || snap.Stats[0].Memory != 50000000 {
			t.Fatalf("error %q, stats %+v", snap.Error, snap.Stats)
		}
	}
	if n := dfReads.Load(); n != 1 {
		t.Errorf("%d disk reads side by side, want 1", n)
	}

	// What was removed meanwhile is measured anew, not after the old read.
	slow.Store(false)
	sc.InvalidateDiskCache()
	for deadline := time.Now().Add(5 * time.Second); len(sc.Latest().DiskUsage) == 0; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("no disk usage")
		}
		sc.collectOnce(ctx)
	}
}

// An engine that walks the containers' layers for too long is listed without their sizes.
func TestSlowSizesLeaveTheList(t *testing.T) {
	sc, _ := slowEngine(t, func(r *http.Request) bool {
		q := r.URL.Query().Get("size")
		return strings.HasSuffix(r.URL.Path, "/containers/json") && (q == "1" || q == "true")
	})
	sc.collectOnce(context.Background())
	if snap := sc.Latest(); snap.Error != "" || len(snap.Containers) != 1 || len(snap.Stats) != 1 {
		t.Fatalf("error %q, %d containers, %d stats", snap.Error, len(snap.Containers), len(snap.Stats))
	}
}
