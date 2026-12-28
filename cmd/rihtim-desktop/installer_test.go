package main

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func readText(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return strings.ReplaceAll(string(b), "\r\n", "\n")
}

// The installer knows that the app runs by the mutex Wails holds for the single instance lock: with
// another name it would try to replace the files of a running app.
func TestInstallerSeesTheRunningApp(t *testing.T) {
	id := regexp.MustCompile(`UniqueId:\s*"([^"]+)"`).FindStringSubmatch(readText(t, "main.go"))
	if id == nil {
		t.Fatal("main.go has no single instance lock")
	}
	mutex := "wails-app-" + id[1] + "sim"
	if !strings.Contains(readText(t, "../../installer/windows/rihtim.iss"), "\nAppMutex="+mutex+"\n") {
		t.Errorf("the installer does not wait for %s", mutex)
	}
}

// It must stay an installer that needs no administrator, updates in place and is read as UTF-8.
func TestInstallerIsForTheUserOnly(t *testing.T) {
	script := readText(t, "../../installer/windows/rihtim.iss")
	if !strings.HasPrefix(script, "\ufeff") {
		t.Error("no byte order mark: Rıhtım would be written in the system's code page")
	}
	for _, line := range []string{
		"PrivilegesRequired=lowest",
		`DefaultDirName={userpf}\Rihtim`,
		"AppId={{8F0B7C52-3E0D-4C7B-9C55-6B1E2F7D4A93}",
	} {
		if !strings.Contains(script, "\n"+line+"\n") {
			t.Errorf("the installer lacks %s", line)
		}
	}
	if regexp.MustCompile(`(?i)HKLM|\{commonpf|\{autopf`).MatchString(script) {
		t.Error("the installer writes outside the user's own places")
	}
}

// A release has both: the installer, tried before it is published, and the portable zip.
func TestReleaseHasInstallerAndPortable(t *testing.T) {
	workflow := readText(t, "../../.github/workflows/build.yml")
	_, build, _ := strings.Cut(workflow, "\n  binaries:\n")
	build, _, _ = strings.Cut(build, "\n  binaries-macos:\n")
	made, tried, kept := strings.Index(build, `installer\windows\rihtim.iss`), strings.Index(build, "installer/windows/test.ps1"), strings.Index(build, "name: rihtim-windows-setup")
	if made < 0 || tried < made || kept < tried {
		t.Errorf("the installer is not made, tried and kept in this order: %d %d %d", made, tried, kept)
	}
	_, release, _ := strings.Cut(workflow, "\n  release:\n")
	release, _, _ = strings.Cut(release, "\n  release-macos:\n")
	for _, part := range []string{"name: rihtim-windows-setup", "release/*.exe release/*.zip"} {
		if !strings.Contains(release, part) {
			t.Errorf("the release lacks %q", part)
		}
	}
}

// Windows shows a file's version in its properties: both programs get the release's number, and the
// build stops where they do not have it.
func TestReleaseFilesTellTheirVersion(t *testing.T) {
	workflow := readText(t, "../../.github/workflows/build.yml")
	for _, want := range []string{"for app in rihtim rihtim-desktop", "--file-version \"$number\" --product-version \"$number\"", "$info.FileVersion -ne $version"} {
		if !strings.Contains(workflow, want) {
			t.Errorf("build.yml lacks %s", want)
		}
	}
	for _, app := range []string{"rihtim", "rihtim-desktop"} {
		if !strings.Contains(readText(t, "../"+app+"/winres/winres.json"), `"RT_VERSION"`) {
			t.Errorf("%s has no version resource", app)
		}
	}
}

// The setup's pictures are Rıhtım's, of the shapes Inno Setup draws them in, for ordinary and sharp screens.
func TestInstallerShowsTheLogo(t *testing.T) {
	script := readText(t, "../../installer/windows/rihtim.iss")
	for directive, shape := range map[string][2]int{`WizardSmallImageFile=images\logo-*.bmp`: {1, 1}, `WizardImageFile=images\side-*.bmp`: {164, 314}} {
		if !strings.Contains(script, "\n"+directive+"\n") {
			t.Errorf("the installer lacks %s", directive)
		}
		_, pattern, _ := strings.Cut(directive, "=")
		files, _ := filepath.Glob("../../installer/windows/" + strings.ReplaceAll(pattern, `\`, "/"))
		if len(files) < 3 {
			t.Errorf("%s: only %d pictures", pattern, len(files))
		}
		for _, f := range files {
			b, err := os.ReadFile(f)
			if err != nil || len(b) < 54 || string(b[:2]) != "BM" {
				t.Fatalf("%s is no bitmap: %v", f, err)
			}
			w, h := int(binary.LittleEndian.Uint32(b[18:])), int(binary.LittleEndian.Uint32(b[22:]))
			if d := w*shape[1] - h*shape[0]; d > shape[1] || d < -shape[1] {
				t.Errorf("%s is %dx%d", f, w, h)
			}
		}
	}
}
