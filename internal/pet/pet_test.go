package pet

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// webpSize is the size a WebP picture with an alpha channel tells in its first bytes, 0 when it is none.
func webpSize(b []byte) (int, int) {
	if len(b) < 30 || !bytes.Equal(b[8:16], []byte("WEBPVP8X")) {
		return 0, 0
	}
	at := func(i int) int { return int(b[i]) | int(b[i+1])<<8 | int(b[i+2])<<16 }
	return at(24) + 1, at(27) + 1
}

// Every mascot of the registry has all that the page asks for: pictures of the sizes the manifest tells, and each
// animation with frames that are there.
func TestMascots(t *testing.T) {
	if _, err := load(); err != nil {
		t.Fatal(err)
	}
	ids := map[string]bool{}
	for _, m := range Mascots() {
		ids[m.ID] = true
		if m.Name == "" || m.Subtitle == "" || m.Description == "" || m.En.Subtitle == "" || m.En.Description == "" {
			t.Errorf("%s: a text is missing: %+v", m.ID, m)
		}
		var s struct {
			Atlas struct{ Columns, Rows, Cell int } `json:"atlas"`
			Tail  struct {
				X, Y, Width, Height int
				Length              float64 `json:"length_ratio"`
				Thick               float64 `json:"thickness_ratio"`
			} `json:"tail"`
			Frames []struct {
				ID     string     `json:"id"`
				Ground bool       `json:"ground_aligned"`
				Row    int        `json:"row"`
				Col    int        `json:"col"`
				Tail   []float64  `json:"tail_root"`
				Span   [2]float64 `json:"foot_span_x_ratio"`
			} `json:"frames"`
			Animations map[string]struct {
				Frames []string `json:"frames"`
				FPS    float64  `json:"fps"`
				Stride float64  `json:"stride_ratio"`
			} `json:"animations"`
		}
		if err := json.Unmarshal(m.Sprites, &s); err != nil {
			t.Fatal(err)
		}
		a, l := s.Atlas, s.Tail
		for path, size := range map[string][2]int{m.Atlas: {a.Columns * a.Cell, a.Rows * a.Cell}, m.Thumbnail: {128, 128}} {
			data, err := assets.ReadFile(path)
			if err != nil {
				t.Error(err)
				continue
			}
			if w, h := webpSize(data); w != size[0] || h != size[1] {
				t.Errorf("%s: %dx%d, want %v", path, w, h, size)
			}
		}
		if l.Width <= 0 || l.Height <= 0 || l.X+l.Width > a.Columns*a.Cell || l.Y+l.Height > a.Rows*a.Cell || l.Length <= 0 || l.Thick <= 0 {
			t.Errorf("%s: its tail is not in its sheet: %+v", m.ID, l)
		}
		frames, tails := map[string]bool{}, map[string]bool{}
		for _, f := range s.Frames {
			frames[f.ID] = true
			tails[f.ID] = len(f.Tail) == 2
			if f.Row >= a.Rows || f.Col >= a.Columns || f.Span[0] < 0 || f.Span[1] > 1 || f.Span[0] >= f.Span[1] {
				t.Errorf("%s/%s: row %d, column %d, feet %v", m.ID, f.ID, f.Row, f.Col, f.Span)
			}
		}
		for _, name := range []string{"idle", "walk", "rise", "sit", "turn_out", "turn_in", "jump_prepare", "pounce_prepare", "lick", "jump_air", "fall", "land", "dragged", "stretch", "yawn", "sleep", "alert_error", "celebrate", "curious_watch", "dismiss_wave"} {
			an := s.Animations[name]
			if len(an.Frames) == 0 || an.FPS <= 0 {
				t.Errorf("%s: no animation %s", m.ID, name)
			}
			for _, f := range an.Frames {
				if !frames[f] {
					t.Errorf("%s: %s has no frame %s", m.ID, name, f)
				}
			}
		}
		for _, id := range []string{"idle_sit_0", "walk_0", "stand_0", "turn_0", "turn_1", "crouch_0", "leap_up_0", "leap_down_0", "lick_0", "curious_watch_0"} {
			if !tails[id] {
				t.Errorf("%s: %s does not tell where its tail begins", m.ID, id)
			}
		}
		if w := s.Animations["walk"]; w.Stride <= 0 || len(w.Frames) < 12 {
			t.Errorf("%s: walks in %d pictures, %v of its height a stride", m.ID, len(w.Frames), w.Stride)
		}
	}
	if !ids["felix"] || !ids["kaptan_capa"] {
		t.Errorf("mascots: %v", ids)
	}
}

func TestHandler(t *testing.T) {
	h := Handler(http.NotFoundHandler())
	get := func(path string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		return w
	}
	w := get("/pet/mascots.js")
	var r registry
	if err := json.Unmarshal([]byte(strings.TrimSuffix(strings.TrimPrefix(w.Body.String(), "var RIHTIM_PETS = "), ";\n")), &r); err != nil {
		t.Fatal(err)
	}
	if len(r.Mascots) != len(Mascots()) || r.Settings == nil || *r.Settings != Default() {
		t.Errorf("the page gets %+v", r)
	}
	for _, m := range r.Mascots {
		for _, p := range []string{m.Atlas, m.Thumbnail} {
			if w := get("/pet/" + p); w.Code != 200 || w.Header().Get("Content-Type") != "image/webp" {
				t.Errorf("%s: %d %s", p, w.Code, w.Header().Get("Content-Type"))
			}
		}
	}
	if w := get("/pet/stand.js"); w.Code != 200 || w.Body.String() != string(StandJS) || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/javascript") {
		t.Errorf("stand.js: %d %s", w.Code, w.Header())
	}
	for _, p := range []string{"/index.html", "/pet/pet.go", "/pet/assets/none.png"} {
		if w := get(p); w.Code != http.StatusNotFound {
			t.Errorf("%s: %d", p, w.Code)
		}
	}
}
