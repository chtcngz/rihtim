package spring

import (
	"fmt"
	"testing"
)

func TestThreads(t *testing.T) {
	b := newBoot()
	frame := func(class, method string, native bool) string {
		return fmt.Sprintf(`{"className":%q,"methodName":%q,"fileName":"X.java","lineNumber":7,"nativeMethod":%v}`, class, method, native)
	}
	thread := func(id int, name, state string, owner int, frames string) string {
		return fmt.Sprintf(`{"threadId":%d,"threadName":%q,"threadState":%q,"lockName":"L","lockOwnerId":%d,"stackTrace":[%s]}`, id, name, state, owner, frames)
	}
	b.gives = map[string]string{"/threaddump": `{"threads":[` +
		thread(1, "z", "BLOCKED", 2, frame("a.B", "run", false)) + "," +
		thread(2, "y", "BLOCKED", 1, "") + "," +
		thread(3, "x", "WAITING", 1, frame("jdk.internal.misc.Unsafe", "park", true)) + "," +
		thread(4, "poll", "RUNNABLE", -1, frame("sun.nio.ch.EPoll", "wait", true)) + "," +
		thread(5, "nap", "TIMED_WAITING", -1, frame("java.lang.Thread", "sleep0", true)) + "," +
		thread(6, "idle", "WAITING", -1, frame("jdk.internal.misc.Unsafe", "park", true)) + "," +
		thread(7, "busy", "RUNNABLE", -1, frame("a.B", "run", false)) + "," +
		thread(9, "vm", "RUNNABLE", -1, "") + "," +
		thread(8, "ours", "RUNNABLE", -1, frame("org.springframework.boot.actuate.management.ThreadDumpEndpoint", "threadDump", false)) + `]}`}
	v, err := look(t, b).Threads(t.Context(), "k")
	if err != nil || !v.Open {
		t.Fatal(v, err)
	}
	got := ""
	for _, x := range v.List {
		got += x.Name + ":" + x.State + ":" + x.Owner + " "
	}
	if want := "busy:running: idle:waiting: nap:sleeping: poll:network: vm:waiting: x:blocked:z y:blocked:z z:blocked:y "; got != want {
		t.Errorf("%s\nwant %s", got, want)
	}
	if s := v.List[0].Stack; len(s) != 1 || s[0] != "a.B.run(X.java:7)" {
		t.Error(s)
	}
	if s := v.List[1].Stack; s[0] != "jdk.internal.misc.Unsafe.park(Native Method)" {
		t.Error(s)
	}
	if fmt.Sprint(v.Dead) != "[[z y]]" {
		t.Error(v.Dead)
	}
	if v, err = look(t, newBoot()).Threads(t.Context(), "k"); err != nil || v.Open || v.List == nil || v.Dead == nil {
		t.Errorf("%+v %v", v, err)
	}
}

func TestDeadlocks(t *testing.T) {
	// 1 → 2 → 3 → 2, and 4 ⇄ 5; 6 waits for one that has gone.
	var threads []rawThread
	for id, owner := range map[int64]int64{1: 2, 2: 3, 3: 2, 4: 5, 5: 4, 6: 9} {
		threads = append(threads, rawThread{ThreadID: id, ThreadName: fmt.Sprint(id), LockOwnerID: owner})
	}
	if got := deadlocks(threads); len(got) != 2 || len(got[0]) != 2 || len(got[1]) != 2 {
		t.Error(got)
	}
}
