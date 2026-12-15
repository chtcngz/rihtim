package main

import (
	"fmt"
	"strings"
	"testing"
)

func TestEventWriterBoundsRetainedTaskOutput(t *testing.T) {
	w := &eventWriter{limit: 5}
	for _, part := range []string{"ab", "cdef", "g"} {
		if n, err := w.Write([]byte(part)); err != nil || n != len(part) {
			t.Fatalf("write: %d %v", n, err)
		}
	}
	if w.String() != "abcde" || w.pending.String() != "abcdefg" {
		t.Fatalf("retained %q, pending %q", w.String(), w.pending.String())
	}
}

func TestEventWriterLeavesOutWhatComesTooFast(t *testing.T) {
	w := &eventWriter{max: 100}
	w.Write([]byte("end of a line\n"))
	for i := 0; i < 50; i++ {
		fmt.Fprintf(w, "line %02d\n", i)
	}
	w.Write([]byte("begun"))
	text := string(w.head) + fmt.Sprintf("[%d left out]\n", w.skipped) + w.pending.String()
	if !strings.HasPrefix(text, "end of a line\n[") || !strings.HasSuffix(text, "line 49\nbegun") {
		t.Fatalf("batch %q", text)
	}
	// Every line is there, or counted as left out.
	shown := strings.Count(w.pending.String(), "\n")
	if shown+w.skipped != 50 || w.pending.Len() > w.max {
		t.Errorf("%d shown, %d left out, %d bytes pending: %q", shown, w.skipped, w.pending.Len(), text)
	}
}

func TestEventWriterWithoutMaxKeepsAll(t *testing.T) {
	w := &eventWriter{}
	for i := 0; i < 1000; i++ {
		fmt.Fprintf(w, "line %d\n", i)
	}
	if w.skipped != 0 || strings.Count(w.pending.String(), "\n") != 1000 {
		t.Errorf("%d left out", w.skipped)
	}
}
