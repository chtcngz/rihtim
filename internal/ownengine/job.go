package ownengine

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"
)

// Job is work on the whole engine that has it stopped for a while: a backup, putting one back, making its disk smaller or moving it. It is
// on disk from before the engine is stopped until its containers run again, so that one that was cut
// short is finished at Rıhtım's next start.
type Job struct {
	Kind string `json:"kind"`
	// The containers that ran.
	Containers []string `json:"containers,omitempty"`
	// What it writes to: a file, or a folder.
	To string `json:"to,omitempty"`
	// When its result took the place of what was there; before that nothing was changed.
	Switched time.Time `json:"switched,omitzero"`
	// What was there before is being brought back.
	Undoing bool `json:"undoing,omitempty"`
}

// begin writes j down, with the containers that run.
func (i *Installer) begin(ctx context.Context, j *Job) error {
	out, err := i.Docker(ctx, nil, "ps", "-q", "--no-trunc")
	if err != nil {
		return fmt.Errorf("the running containers could not be listed, nothing was changed: %w", err)
	}
	j.Containers = strings.Fields(out)
	return i.write(j)
}

func (i *Installer) write(j *Job) error {
	if err := i.mark(func(m *marker) { m.Job = j }); err != nil {
		return fmt.Errorf("it could not be written down, nothing was changed: %w", err)
	}
	return nil
}

// end has the engine run again as it did before j, whatever became of that.
func (i *Installer) end(ctx context.Context, j *Job) error {
	if err := i.start(ctx); err != nil { // j stays: the containers are started once the engine does
		return err
	}
	return errors.Join(i.again(ctx, j.Containers), i.mark(func(m *marker) { m.Job = nil }))
}

func (i *Installer) resumeJob(ctx context.Context, j *Job) error {
	ctx = context.WithoutCancel(ctx)
	i.setup = Setup{Kind: j.Kind}
	i.say("%s was cut short", j.Kind)
	i.events().Add(j.Kind+"-cut", nil)
	switch j.Kind {
	case KindBackup:
		_ = os.Remove(j.To + partial)
		return i.end(ctx, j)
	case KindRestore:
		return i.resumeRestore(ctx, j)
	case KindMove:
		return i.resumeMove(ctx, j)
	}
	// Of a newer Rıhtım.
	return i.end(ctx, j)
}
