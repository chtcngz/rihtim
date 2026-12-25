// Package tray is what the desktop app's icon in the notification area tells: how the open workspace
// and Docker are, in a few words and in the color of the icon's anchor. Showing it (the icon, its menu)
// is the app's.
package tray

import (
	"github.com/chtcngz/rihtim/internal/i18n"
	"github.com/chtcngz/rihtim/internal/stack"
)

// Level is how things stand: the color of the icon's anchor.
type Level int

const (
	Idle    Level = iota // nothing of the workspace runs: a grey anchor
	Running              // the workspace runs: green
	Warn                 // a container of it stopped on its own: amber
	Bad                  // Docker does not answer: red
)

// Levels are every level, for making the icons once.
var Levels = []Level{Idle, Running, Warn, Bad}

// Input is what the tray is made from.
type Input struct {
	// Docker: why the engine does not answer ("" when it answers), the context's name when it is not
	// the local engine, and how many containers run (every project's).
	DockerError string
	Context     string
	Containers  int
	// The open workspace's name ("" when none is open), its services as last read, and whether they
	// were read yet.
	Workspace string
	Services  []stack.ServiceStatus
	Read      bool
	// The title of a task of the whole stack that runs (its start, its stop).
	Busy string
	// Something is being started that Stop all ends first.
	Starting bool
}

// View is what the tray shows.
type View struct {
	Level   Level
	Tooltip string
	Docker  string // the menu's line about Docker
	Stack   string // the menu's line about the open workspace
	// Start all: something of the workspace is on and does not answer. Stop all: something of it runs.
	CanStart bool
	CanStop  bool
}

// Summary counts a workspace's services as the app's sidebar shows them: every service that is on,
// the gateway and the switch included.
type Summary struct {
	On     int // services that are on
	Up     int // of them, those that answer: in Docker, on the developer's machine, a job that finished
	Paused int // deliberately suspended, still stoppable
	Failed int // of them, those whose container stopped on its own
	// A container of the stack runs: there is something to stop.
	AnyRunning bool
	// Everything that is on answers, or waits for the developer's process: nothing to start.
	AllUp bool
}

func Summarize(services []stack.ServiceStatus) Summary {
	s := Summary{AllUp: len(services) > 0}
	for _, svc := range services {
		if c := svc.Container; c != nil && (c.State == "running" || c.State == "restarting" || c.State == "paused") {
			s.AnyRunning = true
		}
		if !svc.Enabled || svc.Idle {
			continue
		}
		s.On++
		switch svc.Where {
		case stack.WhereDocker, stack.WhereHost, stack.WhereDone:
			s.Up++
		case stack.WherePaused:
			s.Paused++
		case stack.WherePinned:
		case stack.WhereDown, stack.WhereRestarting:
			s.Failed++
			s.AllUp = false
		default:
			s.AllUp = false
		}
	}
	return s
}

// Make is the view of what the tray is told.
func Make(in Input) View {
	var v View
	sum := Summarize(in.Services)

	docker := "Docker"
	if in.Context != "" {
		docker += " (" + in.Context + ")"
	}
	switch {
	case in.DockerError != "":
		v.Docker = i18n.F("%s is not answering", docker)
	case in.Containers == 0:
		v.Docker = i18n.F("%s: no container runs", docker)
	case in.Containers == 1:
		v.Docker = i18n.F("%s: 1 container runs", docker)
	default:
		v.Docker = i18n.F("%s: %d containers run", docker, in.Containers)
	}

	switch {
	case in.Workspace == "":
		v.Stack = i18n.T("No workspace is open")
	case in.Busy != "":
		v.Stack = in.Workspace + ": " + i18n.Task(in.Busy) + "…"
	case in.DockerError != "":
		// What was read last is not how things are now.
		v.Stack = i18n.F("%s: waiting for Docker", in.Workspace)
	case !in.Read:
		v.Stack = in.Workspace
	case sum.On == 0:
		v.Stack = i18n.F("%s: no service is on", in.Workspace)
	default:
		v.Stack = i18n.F("%s: %d of %d up", in.Workspace, sum.Up, sum.On)
		if sum.Paused > 0 {
			v.Stack += i18n.F(", %d paused", sum.Paused)
		}
		switch {
		case sum.Failed == 1:
			v.Stack += i18n.T(", 1 stopped on its own")
		case sum.Failed > 1:
			v.Stack += i18n.F(", %d stopped on their own", sum.Failed)
		}
	}

	open := in.Workspace != ""
	switch {
	case in.DockerError != "":
		v.Level = Bad
	case open && in.Read && in.Busy == "" && sum.Failed > 0:
		v.Level = Warn
	case open && sum.AnyRunning, !open && in.Containers > 0:
		v.Level = Running
	}
	v.CanStart = open && in.Read && in.Busy == "" && in.DockerError == "" && !sum.AllUp
	v.CanStop = open && in.DockerError == "" && (in.Starting || in.Busy == "" && sum.AnyRunning)

	tip := v.Stack
	if in.DockerError != "" || !open {
		tip = v.Docker
	}
	v.Tooltip = clip("Rıhtım · "+tip, 120)
	return v
}

// clip keeps at most n characters: Windows cuts a tooltip at 127.
func clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}
