package browser

import (
	"fmt"
	"testing"
)

func TestWhatAScriptIsMadeOf(t *testing.T) {
	// Line 1: 10 of main.js, 5 of vue; line 2: 3 of no source, 7 of @a/b, which goes on from line 1's source.
	s := site{
		"/":           answer(`<script src="/app.js"></script>`),
		"/app.js":     answer("aaaaaaaaaavvvvv\n...bbbbbbb\n//# sourceMappingURL=app.js.map"),
		"/app.js.map": answer(`{"version":3,"sources":["src/main.js","../node_modules/vue/dist/vue.js","../node_modules/.pnpm/@a+b@1/node_modules/@a/b/i.js"],"mappings":"AAAA,UCAA;A,GCAA"}`),
	}
	got, err := Look(t.Context(), Checked{Page: "/", Get: s.get})
	if err != nil {
		t.Fatal(err)
	}
	if want := "[{ 10} {@a/b 7} {vue 5} {? 34}]"; fmt.Sprint(got.Parts) != want {
		t.Errorf("%v, want %s", got.Parts, want)
	}
	sizes := map[string]int{"?": 1}
	for i := range 20 {
		sizes[fmt.Sprint("p", i)] = 100 + i
	}
	if l := largest(sizes); len(l) != shownParts+1 || l[0].Name != "p19" || l[shownParts].Name != "?" || l[shownParts].Size != 1+12*100+66 {
		t.Errorf("%+v", l)
	}
	if (&sourceMap{Mappings: "!!"}).parts([]byte("x")) != nil {
		t.Error("a broken map has parts")
	}
}
