package pet

import (
	"bytes"
	"encoding/json"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Every mascot of the registry has all that the page asks for: pictures of the sizes the manifest tells, and each
// animation with frames that are there and stand on the ground without a gap.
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
		for path, size := range map[string][2]int{m.AtlasHD: {512, 1024}, m.Atlas: {256, 512}, m.Thumbnail: {128, 128}} {
			data, err := assets.ReadFile(path)
			if err != nil {
				t.Error(err)
				continue
			}
			img, err := png.DecodeConfig(bytes.NewReader(data))
			if err != nil || img.Width != size[0] || img.Height != size[1] {
				t.Errorf("%s: %dx%d (%v), want %v", path, img.Width, img.Height, err, size)
			}
		}
		var s struct {
			Frames []struct {
				ID     string     `json:"id"`
				Ground bool       `json:"ground_aligned"`
				Gap    int        `json:"bottom_gap_px"`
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
		frames := map[string]bool{}
		for _, f := range s.Frames {
			frames[f.ID] = true
			if f.Ground && f.Gap != 0 || f.Span[0] < 0 || f.Span[1] > 1 || f.Span[0] >= f.Span[1] {
				t.Errorf("%s/%s: gap %d, feet %v", m.ID, f.ID, f.Gap, f.Span)
			}
		}
		for _, name := range []string{"idle", "walk", "stand", "jump_prepare", "jump_air", "fall", "land", "dragged", "stretch", "yawn", "sleep", "alert_error", "celebrate", "curious_watch", "dismiss_wave"} {
			a := s.Animations[name]
			if len(a.Frames) == 0 || a.FPS <= 0 {
				t.Errorf("%s: no animation %s", m.ID, name)
			}
			for _, f := range a.Frames {
				if !frames[f] {
					t.Errorf("%s: %s has no frame %s", m.ID, name, f)
				}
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
		for _, p := range []string{m.Atlas, m.AtlasHD, m.Thumbnail} {
			if w := get("/pet/" + p); w.Code != 200 || w.Header().Get("Content-Type") != "image/png" {
				t.Errorf("%s: %d %s", p, w.Code, w.Header().Get("Content-Type"))
			}
		}
	}
	for _, p := range []string{"/index.html", "/pet/pet.go", "/pet/assets/none.png"} {
		if w := get(p); w.Code != http.StatusNotFound {
			t.Errorf("%s: %d", p, w.Code)
		}
	}
}
