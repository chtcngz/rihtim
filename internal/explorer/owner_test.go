package explorer

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/chtcngz/rihtim/internal/docker"
)

// Two Rıhtım windows share one Docker: starting the second must not take the
// tools the first one has open. Only those of a process that is gone go.
func TestCleanupOrphansKeepsAnotherRunningApp(t *testing.T) {
	m, eng := newTestManager(t)
	openReady(t, m)
	owner := eng.specs[0].Labels[ownerLabel]
	if owner == "" || !ownerAlive(owner) {
		t.Fatalf("the tool's owner is not recorded: %q", owner)
	}
	host, _ := os.Hostname()
	eng.orphans = []string{"other-app", "crashed", "reused-pid", "unlabelled", "other-computer"}
	eng.listed = []docker.Container{
		{ID: "other-app", Labels: map[string]string{ownerLabel: owner}},
		{ID: "crashed", Labels: map[string]string{ownerLabel: host + "/2147483000/1"}},
		{ID: "reused-pid", Labels: map[string]string{ownerLabel: fmt.Sprintf("%s/%d/1", host, os.Getpid())}},
		{ID: "unlabelled"},
		{ID: "other-computer", Labels: map[string]string{ownerLabel: host + "-other/1/1"}},
	}
	if _, err := m.CleanupOrphans(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(eng.removed, ","); got != "crashed,reused-pid,unlabelled" {
		t.Fatalf("removed %s", got)
	}
}

// An app that was killed no longer owns its tools.
func TestOwnerOfAKilledProcess(t *testing.T) {
	if os.Getenv("RIHTIM_OWNER_CHILD") == "1" {
		fmt.Println(thisOwner())
		time.Sleep(time.Minute)
		return
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestOwnerOfAKilledProcess$")
	cmd.Env = append(os.Environ(), "RIHTIM_OWNER_CHILD=1")
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	line, err := bufio.NewReader(out).ReadString('\n')
	owner := strings.TrimSpace(line)
	alive := ownerAlive(owner)
	_ = cmd.Process.Kill()
	_ = cmd.Wait()
	if err != nil || !alive {
		t.Fatalf("running owner %q not recognized: %v", owner, err)
	}
	if ownerAlive(owner) {
		t.Fatal("a killed app still counts as running")
	}
}
