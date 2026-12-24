package main

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/shirou/gopsutil/v4/disk"

	"github.com/chtcngz/rihtim/internal/docker"
	"github.com/chtcngz/rihtim/internal/explorer"
	"github.com/chtcngz/rihtim/internal/i18n"
	"github.com/chtcngz/rihtim/internal/importer"
	"github.com/chtcngz/rihtim/internal/run"
	"github.com/chtcngz/rihtim/internal/snapshot"
	"github.com/chtcngz/rihtim/internal/stack"
	"github.com/chtcngz/rihtim/internal/workspaces"
)

// The snapshots of a workspace (Workspace Tools › Snapshots, frontend/snapshots.js). Taking one,
// restoring one and recovering from an interrupted restore hold the app: no task starts and no file,
// container or volume is changed from it meanwhile. The app does not quit under them either, and the
// window says why.

const (
	titleTake    = "Take a snapshot"
	titleRestore = "Restore a snapshot"
	titleCopy    = "Open a snapshot as a new workspace"
	titleRecover = "Bring back the data from before the restore"
	titleBackUp  = "Back up a running database"
)

const (
	holdsTake    = "A snapshot is being taken. Wait for it to end, or cancel it in Activity"
	holdsRestore = "A snapshot is being restored. Wait for it to end, or cancel it in Activity"
	holdsRecover = "The data from before the restore is being brought back. Wait for it to end"
)

type snapshotWork struct {
	task  string // the running task's id
	title string
	holds string // why everything else waits, "" when it does not have to
	quit  bool   // quit once it has ended
	made  string // the workspace the last copy made
}

// held is why nothing else may start now.
func (a *App) held() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.snaps.holds != "" {
		return errors.New(i18n.T(a.snaps.holds))
	}
	return nil
}

// beginChange is called by what changes files, containers or volumes without being a task: refused
// while a snapshot holds the app, which in turn waits for done.
func (a *App) beginChange() (done func(), err error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.snaps.holds != "" {
		return nil, errors.New(i18n.T(a.snaps.holds))
	}
	a.changing++
	return func() {
		a.mu.Lock()
		a.changing--
		a.mu.Unlock()
	}, nil
}

// startSnapshot starts one of the operations; holds is "" for one that may run beside other tasks.
func (a *App) startSnapshot(title, holds string, op func(ctx context.Context, out *eventWriter) error) (string, error) {
	a.mu.Lock()
	refuse := func(why string) (string, error) {
		a.mu.Unlock()
		return "", errors.New(why)
	}
	if a.snaps.task != "" {
		return refuse(i18n.T("Another snapshot or restore is running"))
	}
	service := ""
	if holds != "" {
		service = "*"
		for _, t := range a.tasks {
			if t.Running {
				return refuse(i18n.F("Wait for this to end, or cancel it in Activity: %s", i18n.Task(t.Title)))
			}
		}
		if a.changing > 0 {
			return refuse(i18n.T("Something else is being changed. Try again in a moment"))
		}
	}
	a.snaps = snapshotWork{task: fmt.Sprintf("t%d", a.nextID+1), title: title, holds: holds}
	return a.begin(&task{Title: title, Service: service, Notify: true}, nil, func(ctx context.Context, out *eventWriter) error {
		err := op(ctx, out)
		if err != nil {
			fmt.Fprintln(out, err)
		}
		return err
	}), nil
}

// snapshotEnded lets go of the app once the task id is over, also one cancelled before it began, and
// tells whether to quit now: not with a restore left halfway, the window stays to tell. a.mu is held.
func (a *App) snapshotEnded(id string, err error) (quit bool) {
	if a.snaps.task != id {
		return false
	}
	var pending *snapshot.PendingError
	quit = a.snaps.quit && !errors.As(err, &pending)
	a.snaps.task, a.snaps.holds, a.snaps.quit = "", "", false
	return quit
}

// keepOpen refuses to quit under a snapshot operation, and has the window say why.
func (a *App) keepOpen() bool {
	a.mu.Lock()
	title, id := a.snaps.title, a.snaps.task
	a.mu.Unlock()
	if id == "" {
		return false
	}
	a.tray.quitting.Store(false)
	// Not from within the window's own event.
	go func() {
		wakeWindow(a)
		emit(a.ctx, "snapshot:quit", map[string]any{"task": id, "restore": title == titleRestore, "recover": title == titleRecover, "backup": title == titleBackUp})
	}()
	return true
}

// StopSnapshotAndQuit cancels the running operation, waits until all is as it was, and quits. A
// recovery is not cancelled: the app quits at its end.
func (a *App) StopSnapshotAndQuit() {
	a.mu.Lock()
	id, title := a.snaps.task, a.snaps.title
	a.snaps.quit = id != ""
	a.mu.Unlock()
	switch {
	case id == "":
		a.trayQuit()
	case title != titleRecover:
		a.CancelTask(id)
	}
}

func interrupted(root string) bool {
	var p *snapshot.PendingError
	return errors.As(snapshot.Pending(root), &p) && !p.Running
}

// Snapshots is what the screen shows.
type Snapshots struct {
	List []snapshot.Snapshot
	// Task is the operation that runs now, with its title.
	Task, Title string
	// Interrupted: when the restore started that did not end.
	Interrupted *time.Time
	Variant     bool
	// Made is the workspace the last copy made.
	Made string
	// Databases are the running ones that can be backed up without stopping them, Backups those made.
	Databases []RunningDatabase
	Backups   []snapshot.Backup
}

// RunningDatabase is a container of the workspace that runs a PostgreSQL or a Redis.
type RunningDatabase struct{ ID, Name, Service, Kind string }

func (a *App) snapshotsOf(root string) (*stack.Stack, snapshot.Store, error) {
	s, err := a.current()
	if err != nil {
		return nil, snapshot.Store{}, err
	}
	if root == "" || s.Root != root {
		return nil, snapshot.Store{}, errLabMoved()
	}
	store, err := snapshot.For(root)
	return s, store, err
}

func (a *App) Snapshots(root string) (Snapshots, error) {
	s, store, err := a.snapshotsOf(root)
	if err != nil {
		return Snapshots{}, err
	}
	var v Snapshots
	if v.List, err = store.List(); err != nil {
		return v, err
	}
	var p *snapshot.PendingError
	if errors.As(snapshot.Pending(root), &p) && !p.Running {
		v.Interrupted = &p.Started
	}
	if v.Backups, err = store.ListBackups(); err != nil {
		return v, err
	}
	if c, _, err := s.Load(); err == nil {
		v.Variant = c.IsVariant()
		v.Databases = a.runningDatabases(c.Project)
	}
	a.mu.Lock()
	v.Task, v.Title, v.Made = a.snaps.task, a.snaps.title, a.snaps.made
	a.mu.Unlock()
	return v, nil
}

// SnapshotStep is how far the running operation is ("snapshot:progress").
type SnapshotStep struct {
	Task string `json:"task"`
	snapshot.Step
}

// stepText is a phase in a task's log.
func stepText(s snapshot.Step) string {
	switch s.Phase {
	case "dump":
		return i18n.F("Backing up %s", s.Volume)
	case "archive":
		return i18n.F("Saving %s", s.Volume)
	case "check":
		return i18n.F("Checking the archive of %s", s.Volume)
	case "unpack":
		return i18n.F("Unpacking %s, beside the data in use", s.Volume)
	case "verify":
		return i18n.F("Reading %s back", s.Volume)
	case "swap":
		return i18n.F("Putting %s in place", s.Volume)
	case "undo":
		return i18n.F("Bringing back %s", s.Volume)
	default:
		return i18n.T("Putting the settings files in place")
	}
}

// steps tells the window each step, a few times a second, and the task's log each phase.
func (a *App) steps(out *eventWriter) snapshot.Progress {
	a.mu.Lock()
	id := a.snaps.task
	a.mu.Unlock()
	var phase string
	var told time.Time
	return func(s snapshot.Step) {
		if now := s.Phase + " " + s.Volume; now != phase {
			phase = now
			fmt.Fprintln(out, stepText(s))
		} else if time.Since(told) < 200*time.Millisecond {
			return
		}
		told = time.Now()
		emit(a.ctx, "snapshot:progress", SnapshotStep{id, s})
	}
}

// snapshotNeeds has the helper image on the engine.
func (a *App) snapshotNeeds(ctx context.Context, out *eventWriter) error {
	return a.ensureImage(ctx, snapshot.HelperImage, i18n.T("Reads and writes the volumes of snapshots"), out)
}

// atRest stops the project's containers; startAgain starts those that ran.
func (a *App) atRest(ctx context.Context, s *stack.Stack, project string, out *eventWriter) (startAgain func() error, err error) {
	services, err := snapshot.StopProject(ctx, project, func(id string) {
		if a.guardrails != nil {
			a.guardrails.MarkUserAction(id)
		}
	})
	if len(services) > 0 {
		fmt.Fprintln(out, i18n.F("Stopped: %s", strings.Join(services, ", ")))
	}
	startAgain = func() error {
		if len(services) == 0 {
			return nil
		}
		fmt.Fprintln(out, i18n.F("Starting again: %s", strings.Join(services, ", ")))
		if err := s.StartAgain(context.WithoutCancel(ctx), out, services); err != nil {
			return fmt.Errorf("%s: %w", i18n.T("The services could not be started again"), err)
		}
		return nil
	}
	if err != nil {
		return nil, errors.Join(err, startAgain())
	}
	return startAgain, nil
}

// TakeSnapshot saves the workspace's settings, with data its volumes too: its containers are stopped
// for it, and those that ran start again after.
func (a *App) TakeSnapshot(root, note string, data bool) (string, error) {
	s, store, err := a.snapshotsOf(root)
	if err != nil {
		return "", err
	}
	c, _, err := s.Load()
	if err != nil {
		return "", err
	}
	if err = snapshot.Pending(root); err != nil {
		return "", err
	}
	return a.startSnapshot(titleTake, holdsTake, func(ctx context.Context, out *eventWriter) error {
		startAgain := func() error { return nil }
		if data {
			var err error
			if err = a.snapshotNeeds(ctx, out); err != nil {
				return err
			}
			if startAgain, err = a.atRest(ctx, s, c.Project, out); err != nil {
				return err
			}
		}
		_, err := store.Take(ctx, c, snapshot.Options{Note: strings.TrimSpace(note), Data: data, Progress: a.steps(out)})
		return errors.Join(err, startAgain())
	})
}

// RestoreSnapshot puts a snapshot in the workspace's place; confirm is the project's name, typed. The
// stack is left stopped, or, when the restore did not happen, as it was.
func (a *App) RestoreSnapshot(root, id, confirm string) (string, error) {
	s, store, err := a.snapshotsOf(root)
	if err != nil {
		return "", err
	}
	m, err := store.Get(id)
	if err != nil {
		return "", err
	}
	if confirm != m.Project {
		return "", errors.New(i18n.T("Type the project's name to confirm"))
	}
	c, _, err := s.Load()
	if err != nil {
		// The settings are broken: mending them is what the restore is for.
		if c, err = store.Unread(root, id); err != nil {
			return "", err
		}
	}
	if err = snapshot.Pending(root); err != nil {
		return "", err
	}
	return a.startSnapshot(titleRestore, holdsRestore, func(ctx context.Context, out *eventWriter) error {
		startAgain := func() error { return nil }
		if m.Data {
			var err error
			if err = a.snapshotNeeds(ctx, out); err != nil {
				return err
			}
			if startAgain, err = a.atRest(ctx, s, c.Project, out); err != nil {
				return err
			}
		}
		res, err := store.Restore(ctx, c, id, snapshot.RestoreOptions{Progress: a.steps(out), Room: a.dockerRoom})
		if err != nil {
			var pending *snapshot.PendingError
			if errors.As(err, &pending) {
				return err
			}
			fmt.Fprintln(out, i18n.T("The restore did not happen: the workspace is as it was"))
			return errors.Join(err, startAgain())
		}
		if len(res.Untouched) > 0 {
			fmt.Fprintln(out, i18n.F("Not in the snapshot, left as they are: %s", strings.Join(res.Untouched, ", ")))
		}
		if m.Data && !anonymousVolumes(store, res.Safety) {
			// As after Stop all: containers of the settings replaced do not stay behind.
			if err = s.Down(context.WithoutCancel(ctx), out); err != nil {
				fmt.Fprintln(out, err)
			}
		}
		fmt.Fprintln(out, i18n.T("Restored. What was there before is kept as a safety snapshot. Start the stack when you are ready."))
		return nil
	})
}

// anonymousVolumes tells whether a container has a volume with no name: it is found again only
// through that container, which then has to stay.
func anonymousVolumes(store snapshot.Store, id string) bool {
	m, err := store.Get(id)
	return err != nil || slices.ContainsFunc(m.Outside, func(o snapshot.Outside) bool {
		return o.Type == "volume" && o.Service != "" && len(o.Source) == 64
	})
}

// dockerRoom is the free space of the disk Docker Desktop's disk image grows on.
func (a *App) dockerRoom(ctx context.Context) (int64, bool) {
	if a.contexts.Active().Type != docker.ContextLocal {
		return 0, false
	}
	s, err := engineManager().Storage(ctx)
	if err != nil || s.Folder == "" {
		return 0, false
	}
	u, err := disk.UsageWithContext(ctx, s.Folder)
	if err != nil {
		return 0, false
	}
	return int64(u.Free), true
}

// otherEngine is RecoverRestore's error on another engine than the restore's: the window asks, and
// calls it with anyEngine.
const otherEngine = "other-engine"

// RecoverRestore ends the workspace's interrupted restore: its data and settings are as before it.
func (a *App) RecoverRestore(root string, anyEngine bool) (string, error) {
	s, store, err := a.snapshotsOf(root)
	if err != nil {
		return "", err
	}
	project, err := store.Interrupted()
	if err != nil {
		return "", err
	}
	if !anyEngine {
		ctx, cancel := a.withTimeout(15 * time.Second)
		defer cancel()
		if err = store.SameEngine(ctx); errors.Is(err, snapshot.ErrOtherEngine) {
			return "", errors.New(otherEngine)
		} else if err != nil {
			return "", err
		}
	}
	return a.startSnapshot(titleRecover, holdsRecover, func(ctx context.Context, out *eventWriter) error {
		if project != "" {
			if err := a.snapshotNeeds(ctx, out); err != nil {
				return err
			}
			// Docker may have started them itself when it came back.
			if _, err := a.atRest(ctx, s, project, out); err != nil {
				return err
			}
		}
		res, err := store.Recover(ctx, anyEngine, a.steps(out))
		if err != nil {
			return err
		}
		if res.Undone {
			fmt.Fprintln(out, i18n.T("The workspace is as it was before the restore."))
		} else {
			fmt.Fprintln(out, i18n.T("The restore had finished: the workspace is as in the snapshot."))
		}
		for _, k := range res.Kept {
			fmt.Fprintln(out, i18n.F("Edited after the interruption, kept as %s", k))
		}
		return nil
	})
}

// CopySnapshot makes a new workspace from a snapshot, beside the one it is of.
func (a *App) CopySnapshot(root, id, name string) (string, error) {
	_, store, err := a.snapshotsOf(root)
	if err != nil {
		return "", err
	}
	m, err := store.Get(id)
	if err != nil {
		return "", err
	}
	project := importer.ProjectName(name)
	if strings.TrimSpace(name) == "" || project == m.Project {
		return "", errors.New(i18n.T("The new workspace needs another project name"))
	}
	dest := workspaces.FreeFolder(workspaces.Home(), project)
	return a.startSnapshot(titleCopy, "", func(ctx context.Context, out *eventWriter) error {
		if len(m.Volumes) > 0 {
			if err := a.snapshotNeeds(ctx, out); err != nil {
				return err
			}
		}
		err := store.CopyTo(ctx, id, dest, project, a.steps(out), func(dest string, _ []string) error {
			return ownVolumes(ctx, dest, m)
		})
		if err != nil {
			return err
		}
		if err = workspaces.Add("", dest, false); err != nil {
			return err
		}
		a.mu.Lock()
		a.snaps.made = dest
		a.mu.Unlock()
		fmt.Fprintln(out, i18n.F("Made the workspace %s", dest))
		return nil
	})
}

// ownVolumes refuses a copy that would use the original's volumes: compose gives a volume with a name
// of its own (name:) that name in any project.
func ownVolumes(ctx context.Context, dest string, of snapshot.Snapshot) error {
	if len(of.Volumes) == 0 {
		return nil
	}
	s, err := stack.Open(dest)
	if err != nil {
		return err
	}
	plan, err := s.StackVolumePlan(ctx)
	if err != nil {
		return err
	}
	for _, name := range plan.Delete {
		for _, v := range of.Volumes {
			if v.Name == name {
				return errors.New(i18n.F("The volume %s has a fixed name in the compose file: the new workspace would use the same data. Restore the snapshot in place instead", name))
			}
		}
	}
	return nil
}

func (a *App) DeleteSnapshot(root, id string) error {
	_, store, err := a.snapshotsOf(root)
	if err != nil {
		return err
	}
	started := time.Now()
	err = store.Delete(id)
	status, detail := "ok", ""
	if err != nil {
		status, detail = "error", err.Error()
	}
	a.recordAudit("delete", "snapshot:"+id[:min(12, len(id))], status, time.Since(started), detail)
	return err
}

// ShowSnapshot shows a snapshot's files and archives in the file manager.
func (a *App) ShowSnapshot(root, id string) error {
	_, store, err := a.snapshotsOf(root)
	if err != nil {
		return err
	}
	if _, err = store.Get(id); err != nil {
		return err
	}
	a.RevealPath(store.Folder(id))
	return nil
}

// --- backups of a running database -----------------------------------------------------------------------

// runningDatabases are the project's PostgreSQL and Redis containers; none where Docker does not answer.
func (a *App) runningDatabases(project string) []RunningDatabase {
	found := []RunningDatabase{}
	cl := a.contexts.ActiveClient()
	if cl == nil {
		return found
	}
	ctx, cancel := a.withTimeout(5 * time.Second)
	defer cancel()
	list, err := cl.ContainersFilteredAPI(ctx, false, map[string][]string{"label": {"com.docker.compose.project=" + project}})
	if err != nil {
		return found
	}
	for _, c := range list {
		kind := explorer.DetectType(explorer.Providers(), explorer.TargetOfListed(c))
		if c.State == "running" && (kind == "postgres" || kind == "redis") {
			found = append(found, RunningDatabase{c.ID, c.Name, c.Service, kind})
		}
	}
	slices.SortFunc(found, func(a, b RunningDatabase) int { return strings.Compare(a.Name, b.Name) })
	return found
}

// BackUpDatabase saves what a running PostgreSQL or Redis of the workspace holds, without stopping it.
// Other tasks may run beside it.
func (a *App) BackUpDatabase(root, containerID string) (string, error) {
	s, store, err := a.snapshotsOf(root)
	if err != nil {
		return "", err
	}
	c, _, err := s.Load()
	if err != nil {
		return "", err
	}
	if err = snapshot.Pending(root); err != nil {
		return "", err
	}
	if a.explorers == nil {
		return "", errors.New("service explorers are unavailable")
	}
	return a.startSnapshot(titleBackUp, "", func(ctx context.Context, out *eventWriter) error {
		ctx = run.PinDocker(ctx)
		cl := a.contexts.ActiveClient()
		if cl == nil {
			return errors.New("Docker is not reachable")
		}
		t, access, err := a.explorers.Access(ctx, cl, containerID)
		if err != nil {
			return err
		}
		if t.Labels["com.docker.compose.project"] != c.Project {
			return errLabMoved()
		}
		b, err := store.BackUp(ctx, c, snapshot.Database{Kind: access.Kind, Container: t.ID, Name: t.Name,
			Service: t.Labels["com.docker.compose.service"], Image: t.Image, Port: access.Port,
			User: access.User, Password: access.Password, Database: access.Database}, a.steps(out))
		if err != nil {
			return err
		}
		fmt.Fprintln(out, i18n.F("Saved and checked: %s", store.BackupFolder(b.ID)))
		return nil
	})
}

func (a *App) DeleteDatabaseBackup(root, id string) error {
	_, store, err := a.snapshotsOf(root)
	if err != nil {
		return err
	}
	started := time.Now()
	err = store.DeleteBackup(id)
	status, detail := "ok", ""
	if err != nil {
		status, detail = "error", err.Error()
	}
	a.recordAudit("delete", "database backup:"+id, status, time.Since(started), detail)
	return err
}

// ShowDatabaseBackup shows a backup's files in the file manager.
func (a *App) ShowDatabaseBackup(root, id string) error {
	_, store, err := a.snapshotsOf(root)
	if err != nil {
		return err
	}
	if _, err = store.Backup(id); err != nil {
		return err
	}
	a.RevealPath(store.BackupFolder(id))
	return nil
}
