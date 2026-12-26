package spring

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
)

// Threads are what a service's threads do at one moment.
type Threads struct {
	Open bool       `json:"open"` // it tells
	List []Thread   `json:"list"`
	Dead [][]string `json:"dead"` // names of those that wait for each other, for good
}

type Thread struct {
	ID    int64    `json:"id"`
	Name  string   `json:"name"`
	State string   `json:"state"` // running | network | waiting | sleeping | blocked
	Lock  string   `json:"lock"`  // what it waits for
	Owner string   `json:"owner"` // the thread that holds it
	Stack []string `json:"stack"` // the newest call first
}

type rawThread struct {
	ThreadName, ThreadState, LockName string
	ThreadID, LockOwnerID             int64
	StackTrace                        []struct {
		ClassName, MethodName, FileName string
		LineNumber                      int
		NativeMethod                    bool
	}
}

// Threads reads them.
func (m *Manager) Threads(ctx context.Context, key string) (Threads, error) {
	s, ctx, done, err := m.known(ctx, key)
	defer done()
	if err != nil {
		return Threads{}, err
	}
	out := Threads{List: []Thread{}, Dead: [][]string{}}
	code, body, err := s.client.call(ctx, s.at, http.MethodGet, "/threaddump", nil)
	if err != nil || code != http.StatusOK {
		return out, err
	}
	var raw struct{ Threads []rawThread }
	if err := json.Unmarshal(body, &raw); err != nil {
		return out, err
	}
	out.Open = true
	names := map[int64]string{}
	for _, t := range raw.Threads {
		names[t.ThreadID] = t.ThreadName
	}
	for _, r := range raw.Threads {
		t := Thread{ID: r.ThreadID, Name: r.ThreadName, State: r.state(), Lock: r.LockName, Owner: names[r.LockOwnerID], Stack: []string{}}
		ours := false
		for _, f := range r.StackTrace {
			ours = ours || strings.Contains(f.ClassName, ".actuate.management.ThreadDumpEndpoint")
			where := f.FileName
			switch {
			case f.NativeMethod:
				where = "Native Method"
			case where == "":
				where = "Unknown Source"
			case f.LineNumber > 0:
				where = fmt.Sprintf("%s:%d", where, f.LineNumber)
			}
			t.Stack = append(t.Stack, fmt.Sprintf("%s.%s(%s)", f.ClassName, f.MethodName, where))
		}
		if !ours { // the one that answers this very question
			out.List = append(out.List, t)
		}
	}
	slices.SortStableFunc(out.List, func(a, b Thread) int { return strings.Compare(a.Name, b.Name) })
	out.Dead = deadlocks(raw.Threads)
	return out, nil
}

func (r rawThread) state() string {
	switch r.ThreadState {
	case "BLOCKED":
		return "blocked"
	case "WAITING", "TIMED_WAITING":
		if len(r.StackTrace) > 0 && r.StackTrace[0].ClassName == "java.lang.Thread" && strings.HasPrefix(r.StackTrace[0].MethodName, "sleep") {
			return "sleeping"
		}
		if r.LockOwnerID > 0 { // a java.util.concurrent lock
			return "blocked"
		}
		return "waiting"
	}
	// Java calls its own idle threads running ones, and those that wait for the network.
	if len(r.StackTrace) == 0 || strings.HasPrefix(r.StackTrace[0].ClassName, "java.lang.ref.") {
		return "waiting"
	}
	if r.StackTrace[0].NativeMethod {
		for _, p := range []string{"sun.nio.ch.", "java.net.", "io.netty.channel.epoll.", "io.netty.channel.kqueue."} {
			if strings.HasPrefix(r.StackTrace[0].ClassName, p) {
				return "network"
			}
		}
	}
	return "running"
}

// deadlocks are the rings of threads in which each waits for a lock that the next one holds.
func deadlocks(threads []rawThread) [][]string {
	next, names := map[int64]int64{}, map[int64]string{}
	for _, t := range threads {
		names[t.ThreadID] = t.ThreadName
		if t.LockOwnerID > 0 {
			next[t.ThreadID] = t.LockOwnerID
		}
	}
	out, seen := [][]string{}, map[int64]bool{}
	for _, t := range threads {
		var way []int64
		at := t.ThreadID
		for ; next[at] != 0 && !seen[at]; at = next[at] {
			seen[at] = true
			way = append(way, at)
		}
		if i := slices.Index(way, at); i >= 0 {
			var ring []string
			for _, id := range way[i:] {
				ring = append(ring, names[id])
			}
			out = append(out, ring)
		}
	}
	return out
}
