package main

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// The published go-webview2 ends the app over a refused focus: the app is built with our copy
// (third_party/go-webview2). go.work would keep putting it in place of a newer version, too, that
// an upgraded Wails asks for.
func TestTheAppIsBuiltWithOurWebView2(t *testing.T) {
	read := func(name string) string {
		b, err := os.ReadFile("../../" + name)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	if !regexp.MustCompile(`(?m)^\s*\./third_party/go-webview2$`).MatchString(strings.ReplaceAll(read("go.work"), "\r", "")) {
		t.Error("go.work does not use third_party/go-webview2")
	}
	asked := regexp.MustCompile(`github\.com/wailsapp/go-webview2 (v\S+)`).FindStringSubmatch(read("go.mod"))
	if asked == nil {
		t.Fatal("go.mod names no go-webview2")
	}
	if !strings.Contains(read("third_party/go-webview2/README.md"), "go-webview2) "+asked[1]+" ") {
		t.Errorf("go.mod asks for go-webview2 %s, third_party has another: see its README, Upgrading", asked[1])
	}
}
