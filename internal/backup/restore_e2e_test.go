package backup

import (
	"bytes"
	"context"
	"os/exec"
	"strings"
	"testing"
)

// What a volume holds stays whole when the archive ends early, and is exchanged for the archive's
// files, hidden ones, owner and mode included, when it does not.
func TestE2EExtractReplacesAllOrNothing(t *testing.T) {
	if exec.Command("docker", "info").Run() != nil {
		t.Skip("no Docker engine")
	}
	if exec.Command("docker", "image", "inspect", archiveImage).Run() != nil {
		if out, err := exec.Command("docker", "pull", "-q", archiveImage).CombinedOutput(); err != nil {
			t.Skipf("no %s: %s", archiveImage, out)
		}
	}
	const from, to = "rihtim-test-extract-from", "rihtim-test-extract-to"
	drop := func() { exec.Command("docker", "volume", "rm", "-f", from, to).Run() }
	drop()
	t.Cleanup(drop)
	sh := func(volume, script string) string {
		t.Helper()
		out, err := exec.Command("docker", "run", "--rm", "-v", volume+":/v", archiveImage, "sh", "-c", "cd /v; "+script).CombinedOutput()
		if err != nil {
			t.Fatalf("%s: %v: %s", script, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	sh(from, "head -c 3000000 /dev/urandom >big; echo new >f; mkdir -p .hidden '-odd name'; echo h >.hidden/h; ln -s f link; chown 70:70 . f; chmod 700 .")
	sh(to, "echo old >f; mkdir .was; echo kept >.was/x")
	const look = "stat -c '%n %u %a' . f; find . | sort; cat f"
	before := sh(to, look)

	ctx := context.Background()
	var archive bytes.Buffer
	if err := defaultArchiveVolume(ctx, from, &archive); err != nil {
		t.Fatal(err)
	}
	if err := defaultExtractVolume(ctx, to, bytes.NewReader(archive.Bytes()[:archive.Len()/2])); err == nil {
		t.Error("half an archive was restored")
	}
	if got := sh(to, look); got != before {
		t.Errorf("a cut restore changed the volume:\n%s\nbefore:\n%s", got, before)
	}
	// A restore the machine's end cut within its renames, before and after all of the old data was put
	// aside: the next one, itself cut here, puts that data back.
	for where, script := range map[string]string{
		"putting aside": "mkdir -p .rihtim-restore/new .rihtim-restore/old; echo new >.rihtim-restore/new/f; mv f .rihtim-restore/old/",
		"moving in":     "mkdir -p .rihtim-restore/new .rihtim-restore/old; mv f .was .rihtim-restore/old/; touch .rihtim-restore/exchanged; echo new >f; echo new >only-new",
	} {
		sh(to, script)
		if err := defaultExtractVolume(ctx, to, bytes.NewReader(archive.Bytes()[:archive.Len()/2])); err == nil {
			t.Error("half an archive was restored")
		}
		if got := sh(to, look); got != before {
			t.Errorf("cut while %s:\n%s\nbefore:\n%s", where, got, before)
		}
	}
	// One that Docker's end cut left its folder: it is no obstacle, and in no backup.
	sh(to, "mkdir -p .rihtim-restore/new; echo half >.rihtim-restore/new/f")
	var again bytes.Buffer
	if err := defaultArchiveVolume(ctx, to, &again); err != nil {
		t.Fatal(err)
	}
	list := exec.Command("tar", "tzf", "-")
	list.Stdin = &again
	if out, err := list.Output(); err != nil || strings.Contains(string(out), restoreStage) || !strings.Contains(string(out), ".was/x") {
		t.Errorf("the backup holds %s (%v)", out, err)
	}
	if err := defaultExtractVolume(ctx, to, &archive); err != nil {
		t.Fatal(err)
	}
	if got, want := sh(to, look+"; readlink link"), sh(from, look+"; readlink link"); got != want {
		t.Errorf("restored:\n%s\nwant:\n%s", got, want)
	}
}
