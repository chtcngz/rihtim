package ownengine

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/chtcngz/rihtim/internal/ownengine/agent"
)

// The engine's disk is a file on Windows' that grows. When that has no room left, a write the engine was
// told is done is lost, and Linux takes the disk away from everybody: nothing runs until WSL is ended. So
// the engine is told how much room there is, and refuses in time what does not fit.

const (
	// changedRoom is a change of the room worth telling.
	changedRoom = 32 << 20
	// fullBelow and roomyAbove are when it is said to be full, and when not anymore.
	fullBelow  = agent.KeepFree + 256<<20
	roomyAbove = agent.KeepFree + 768<<20
)

func far(a, b int64) bool { return a-b >= changedRoom || b-a >= changedRoom }

func (h *Helper) watchRoom(ctx context.Context) {
	if h.Room == nil {
		return
	}
	told := false
	var free, file int64
	for {
		f, s, err := h.Room()
		if err != nil {
			note.Warn("the room on the disk could not be looked at", "err", err)
		} else {
			if full := h.Status().Full; !full && f < fullBelow || full && f > roomyAbove {
				h.update(func(st *Status) { st.Full = !full })
				if full { // it may have ended for it
					if st := h.Status(); st.State == agent.Failed && st.Problem != nil && st.Problem.Code == DiskFull && h.isWanted() {
						_ = h.ask(ctx, http.MethodPost, "/start", nil)
					}
				} else {
					h.Events.Add("full", &Problem{Code: DiskFull, Text: fmt.Sprintf("%.1f GB is free on the disk", float64(f)/(1<<30))})
				}
			}
			if !told || far(f, free) || far(s, file) {
				err := h.ask(ctx, http.MethodPost, fmt.Sprintf("/room?free=%d&file=%d", f, s), nil)
				if err != nil && ctx.Err() == nil && !told {
					note.Warn("the engine could not be told how much room there is", "err", err)
				}
				told, free, file = true, f, s
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(h.RoomEvery):
		}
	}
}

// roomy tells whether the engine's disk can be written again.
func (h *Helper) roomy() bool {
	if h.Room == nil {
		return true
	}
	free, _, err := h.Room()
	return err == nil && free > roomyAbove
}

func readOnly() *Problem {
	return &Problem{Code: DiskFull, Text: "the engine's disk could not be written and is read-only: read-only file system"}
}

// torn tells whether p leaves until WSL let go of the engine's disk.
func torn(p *Problem) bool {
	text := strings.ToLower(p.Text)
	return strings.Contains(text, "read-only file system") || strings.Contains(text, "failure step: 2")
}

// running are the other distributions in WSL's list of those that run.
func running(list string) (others []string) {
	for _, l := range strings.Split(list, "\n") {
		if l = strings.TrimSpace(l); l != "" && l != Distro && !strings.Contains(l, " ") {
			others = append(others, l)
		}
	}
	return others
}
