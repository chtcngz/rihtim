package explorer

import (
	"bytes"
	_ "embed"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"github.com/chtcngz/rihtim/internal/pet"
)

// Rıhtım's shortcuts in a panel. The panel is an iframe of the proxy's origin, whose key presses
// (and mouse, for the mascot) Rıhtım's window never sees. The proxy puts a small script of its own (panelkeys.js) into the
// tools' pages, which hands Rıhtım's own shortcuts over to the window. No tool has to know of it, so
// it works with every version of datacc too.

//go:embed panelkeys.js
var panelKeysJS []byte

// The mascot's part (panelpet.js): the mouse and the focus in the panel, told to Rıhtım's window while it asks.
//
//go:embed panelpet.js
var panelPetJS []byte

// panelScript is what panelKeysPath serves: the scripts in one answer, put into the page by one tag.
var panelScript = bytes.Join([][]byte{panelKeysJS, pet.StandJS, panelPetJS}, []byte("\n"))

// panelKeysPath is the script's address under a session's base path. The proxy answers it.
const panelKeysPath = "/__rihtim/panelkeys.js"

// maxPanelPage: a larger page goes on as it is.
const maxPanelPage = 4 << 20

// pageStart is where a page's head begins. The head's tag may be left out, as in datacc's Kafka page.
func pageStart(page []byte) int {
	for _, tag := range pageTags {
		if at := tag.FindIndex(page); at != nil {
			return at[1]
		}
	}
	return -1
}

var pageTags = []*regexp.Regexp{
	regexp.MustCompile(`(?i)<head(\s[^>]*)?>`),
	regexp.MustCompile(`(?i)<html(\s[^>]*)?>`),
	regexp.MustCompile(`(?i)^\s*<!doctype[^>]*>`),
}

func servePanelKeys(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(panelScript)
}

// wantsPage: the request is a page's load, whose answer panelKeys has to be able to read.
func wantsPage(r *http.Request) bool {
	return r.Method == http.MethodGet && strings.Contains(r.Header.Get("Accept"), "text/html")
}

// addPanelKeys puts the script first in a page, before the tool's own.
func addPanelKeys(resp *http.Response, base string) error {
	if resp.StatusCode != http.StatusOK || resp.Request.Method != http.MethodGet || !wantsPage(resp.Request) ||
		resp.Header.Get("Content-Encoding") != "" || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/html") {
		return nil
	}
	page, err := io.ReadAll(io.LimitReader(resp.Body, maxPanelPage+1))
	if err != nil {
		return err
	}
	at := pageStart(page)
	if len(page) > maxPanelPage || at < 0 {
		resp.Body = struct {
			io.Reader
			io.Closer
		}{io.MultiReader(bytes.NewReader(page), resp.Body), resp.Body}
		return nil
	}
	tag := `<script src="` + base + panelKeysPath + `"></script>`
	out := make([]byte, 0, len(page)+len(tag))
	out = append(out, page[:at]...)
	out = append(out, tag...)
	out = append(out, page[at:]...)
	_ = resp.Body.Close()
	resp.Body = io.NopCloser(bytes.NewReader(out))
	resp.ContentLength = int64(len(out))
	resp.Header.Set("Content-Length", strconv.Itoa(len(out)))
	return nil
}
