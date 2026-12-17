package main

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chtcngz/rihtim/internal/stack"
)

// Callers that come while a Docker check runs share it; a pass answers the next ones, a failure not.
func TestDockerCheckIsShared(t *testing.T) {
	var runs atomic.Int32
	release := make(chan struct{})
	fail := false
	old := checkDocker
	defer func() { checkDocker = old }()
	checkDocker = func(context.Context) error {
		runs.Add(1)
		<-release
		if fail {
			return errors.New("down")
		}
		return nil
	}
	var d dockerCheck
	var wg sync.WaitGroup
	for i := 0; i < 5; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := d.check(context.Background()); err != nil {
				t.Errorf("check: %v", err)
			}
		}()
	}
	time.Sleep(50 * time.Millisecond)
	close(release)
	wg.Wait()
	if n := runs.Load(); n != 1 {
		t.Fatalf("%d checks ran for callers at the same time, want 1", n)
	}
	if err := d.check(context.Background()); err != nil || runs.Load() != 1 {
		t.Fatalf("a fresh pass was not reused: err %v, %d runs", err, runs.Load())
	}

	var f dockerCheck
	fail = true
	if err := f.check(context.Background()); err == nil {
		t.Fatal("a failure was not told")
	}
	if err := f.check(context.Background()); err == nil || runs.Load() != 3 {
		t.Fatalf("a failure was reused: err %v, %d runs", err, runs.Load())
	}
}

// Status() asked while the watcher reads takes the watcher's result; with none under way it reads itself.
func TestStatusJoinsTheWatchersRead(t *testing.T) {
	var r statusReads
	if _, _, ok := r.join(context.Background(), "/w"); ok {
		t.Fatal("joined a read that is not there")
	}
	started, release := make(chan struct{}), make(chan struct{})
	go r.read("/w", func() ([]stack.ServiceStatus, error) {
		close(started)
		<-release
		return []stack.ServiceStatus{{Name: "api"}}, nil
	})
	<-started
	if _, _, ok := r.join(context.Background(), "/other"); ok {
		t.Fatal("joined another workspace's read")
	}
	go func() { time.Sleep(20 * time.Millisecond); close(release) }()
	services, err, ok := r.join(context.Background(), "/w")
	if !ok || err != nil || len(services) != 1 || services[0].Name != "api" {
		t.Fatalf("join = %v, %v, %v", services, err, ok)
	}
}
