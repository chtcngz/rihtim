package main

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// The macOS app opens on the systems its Info.plist names only if it is built for them: the release
// job builds on the newest macOS, and without a target the executable asks for that one (v0.37.1 did
// not open on macOS 15).
func TestMacBundleOpensOnOlderSystems(t *testing.T) {
	read := func(path string) string {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return strings.ReplaceAll(string(b), "\r\n", "\n")
	}
	first := func(pattern, text string) string {
		if m := regexp.MustCompile(pattern).FindStringSubmatch(text); m != nil {
			return m[1]
		}
		return ""
	}
	_, job, _ := strings.Cut(read("../../.github/workflows/build.yml"), "\n  binaries-macos:\n")
	job, _, _ = strings.Cut(job, "\n  release:\n")
	oldest := first(`<key>LSMinimumSystemVersion</key>\s*<string>([^<]+)</string>`, read("icons/Info.plist"))
	if target := first(`MACOSX_DEPLOYMENT_TARGET: "([^"]+)"`, job); oldest == "" || target != oldest {
		t.Errorf("built for macOS %q, Info.plist says %q", target, oldest)
	}
	sign, zip := strings.Index(job, "codesign --force --sign - dist/Rihtim.app"), strings.Index(job, "actions/upload-artifact")
	if sign < 0 || sign < strings.Index(job, `> "$app/Info.plist"`) || sign > zip {
		t.Error("the bundle is not signed once it is complete")
	}
}
