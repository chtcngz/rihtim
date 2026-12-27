package browser

import (
	"encoding/base64"
	"errors"
	"os"
	"testing"
)

func testdata(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// The map of a real Vite build.
func TestFind(t *testing.T) {
	m, err := parseMap(testdata(t, "vite.js.map"), "/assets/vite.js.map")
	if err != nil {
		t.Fatal(err)
	}
	for column, want := range map[int]Place{
		739: {"src/cart.js", 3, "return lines.reduce((sum, line) => sum + line.price, 0);", true},
		760: {"src/cart.js", 3, "return lines.reduce((sum, line) => sum + line.price, 0);", true},
		843: {"src/main.js", 4, "console.log(total({ no: 7 }));", true},
	} {
		if got, ok := m.find(0, column); !ok || got != want {
			t.Errorf("%d: %+v %v", column, got, ok)
		}
	}
	if got, ok := m.find(0, 10); ok {
		t.Error("what Vite itself wrote has no source:", got)
	}
	if got, ok := m.find(7, 0); ok {
		t.Error("no such line:", got)
	}
	// As Turbopack writes it: maps with an offset each.
	joined := &sourceMap{at: "/x.map"}
	joined.Sections = make([]struct {
		Offset struct{ Line, Column int }
		Map    *sourceMap
	}, 2)
	joined.Sections[1].Offset.Line, joined.Sections[1].Offset.Column, joined.Sections[1].Map = 3, 100, m
	if got, ok := joined.find(3, 839); !ok || got.Line != 3 || got.File != "src/cart.js" {
		t.Error(got, ok)
	}
	if got, ok := joined.find(1, 0); ok {
		t.Error("a section without a map:", got)
	}
}

func TestLocateRefusesNonsense(t *testing.T) {
	for _, mappings := range []string{"", ";;", "!!!!", "AAAAAAAAAA", "gggggggggggggggggg", "g"} {
		if s, l, ok := locate(mappings, 0, 5); ok {
			t.Errorf("%q: %d %d", mappings, s, l)
		}
	}
	if _, err := parseMap([]byte(`{"version":3}`), ""); err == nil {
		t.Error("not a map")
	}
	if _, err := parseMap([]byte(`<html>`), ""); err == nil {
		t.Error("a page is no map")
	}
}

func TestSourceName(t *testing.T) {
	cases := map[[2]string]string{
		{"", "../../src/App.vue"}:                                "src/App.vue",
		{"", "webpack://shop/./src/App.vue?1a2b"}:                "src/App.vue",
		{"", "turbopack:///[project]/src/app/page.tsx"}:          "src/app/page.tsx",
		{"src", "cart.ts"}:                                       "src/cart.ts",
		{"webpack:///", "src/cart.ts"}:                           "src/cart.ts",
		{"", "/home/ada/shop/node_modules/vue/dist/vue.js"}:      "node_modules/vue/dist/vue.js",
		{"", "../../node_modules/.pnpm/a@1/node_modules/a/i.js"}: "node_modules/a/i.js",
	}
	for in, want := range cases {
		if got := sourceName(in[0], in[1], "/assets/x.js.map"); got != want {
			t.Errorf("%v: %s, want %s", in, got, want)
		}
	}
	for source, want := range map[string]bool{
		"../../src/App.vue": true, "../../node_modules/vue/dist/vue.js": false, "\x00plugin-vue:export-helper": false,
		"webpack://shop/webpack/bootstrap": false, "../../packages/ui/src/Button.tsx": true,
	} {
		if got := own(source, sourceName("", source, "")); got != want {
			t.Errorf("own(%q) = %v", source, got)
		}
	}
}

func TestFrames(t *testing.T) {
	const at = "http://localhost/assets/a.js"
	for name, stack := range map[string]string{
		"Chrome":  "TypeError: x\n    at total (" + at + ":1:20)\n    at async http://localhost/assets/a.js:2:30\n    at Array.map (<anonymous>)",
		"Firefox": "total@" + at + ":1:20\nasync*@" + at + ":2:30\n",
	} {
		got := frames(stack)
		if len(got) != 2 || got[0].line != 1 || got[0].column != 20 || got[1].line != 2 || got[1].column != 30 || got[0].url.Path != "/assets/a.js" {
			t.Errorf("%s: %+v", name, got)
		}
	}
	if got := frames("Error\n    at window.fetch (http://localhost/shop/__rihtim/browser.js:1:2)"); len(got) != 0 {
		t.Error("Rıhtım's own script:", got)
	}
}

func TestMapOf(t *testing.T) {
	data := testdata(t, "vite.js.map")
	none := errors.New("404")
	for name, tc := range map[string]struct {
		files map[string]string
		found bool
	}{
		"named at the end":     {map[string]string{"/a/x.js": "x\n//# sourceMappingURL=maps/x.map\n", "/a/maps/x.map": string(data)}, true},
		"inline":               {map[string]string{"/a/x.js": "x\n//# sourceMappingURL=data:application/json;base64," + base64.StdEncoding.EncodeToString(data)}, true},
		"beside it, not named": {map[string]string{"/a/x.js": "x", "/a/x.js.map": string(data)}, true},
		"none":                 {map[string]string{"/a/x.js": "x"}, false},
		"the app's page":       {map[string]string{"/a/x.js": "x", "/a/x.js.map": "<!doctype html>"}, false},
		"on another server":    {map[string]string{"/a/x.js": "x\n//# sourceMappingURL=https://maps.example/x.map"}, false},
		"not base64":           {map[string]string{"/a/x.js": "x\n//# sourceMappingURL=data:application/json,%7B%7D"}, false},
	} {
		var asked []string
		m, err := mapOf("/a/x.js", func(p string) ([]byte, error) {
			asked = append(asked, p)
			if f, ok := tc.files[p]; ok {
				return []byte(f), nil
			}
			return nil, none
		})
		if (m != nil) != tc.found || (err == nil) != tc.found {
			t.Errorf("%s: %v %v, asked %v", name, m != nil, err, asked)
		}
	}
}
