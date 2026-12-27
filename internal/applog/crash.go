package applog

import (
	"os"
	"path/filepath"
	"runtime/debug"
	"sort"
	"strings"
)

const (
	keepCrashes = 2
	crashLimit  = 1 << 20 // its beginning says why
)

// CatchCrashes has the Go runtime write why the program crashed, with what every part of it was doing,
// to a file: a program with a window has nowhere else to say it. It gives what the last crash left ("":
// it did not crash). Open comes first.
// What a crash said is cleaned as the log is.
func CatchCrashes(dir, name string, clean Cleaner) string {
	path := filepath.Join(dir, name+"-crash.log")
	last := ""
	if data, err := os.ReadFile(path); err == nil && len(data) > 0 {
		last = clean.Text(string(data[:min(len(data), crashLimit)]))
		if st, err := os.Stat(path); err == nil {
			_ = os.WriteFile(filepath.Join(dir, name+"-crash-"+st.ModTime().Format("20060102-150405")+".log"), []byte(last), 0o600)
		}
		_ = os.Truncate(path, 0)
		old := Crashes(dir, name)
		for len(old) > keepCrashes {
			_ = os.Remove(old[0])
			old = old[1:]
		}
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return last
	}
	_ = debug.SetCrashOutput(f, debug.CrashOptions{}) // it keeps a handle of its own
	_ = f.Close()
	return last
}

// Crashes are the files of the crashes kept, the oldest first.
func Crashes(dir, name string) []string {
	list, _ := filepath.Glob(filepath.Join(dir, name+"-crash-*.log"))
	sort.Strings(list)
	return list
}

// Began marks that the program runs, and tells whether the run before it never came to its Ended: it
// crashed, was ended from outside, or the computer went off.
func Began(dir, name string) (cutShort bool) {
	path := filepath.Join(dir, name+".running")
	_, err := os.Stat(path)
	_ = os.WriteFile(path, nil, 0o600)
	return err == nil
}

// Ended takes Began's mark away.
func Ended(dir, name string) { _ = os.Remove(filepath.Join(dir, name+".running")) }

// Reason is the part of a crash's text that says why: up to the first other goroutine.
func Reason(crash string) string {
	first, _, _ := strings.Cut(crash, "\n\ngoroutine ")
	rest := strings.TrimPrefix(crash, first)
	if i := strings.Index(rest, "\n\ngoroutine "); i >= 0 {
		next := rest[i+2:]
		if j := strings.Index(next, "\n\n"); j >= 0 {
			next = next[:j]
		}
		first += "\n" + next
	}
	return first
}
