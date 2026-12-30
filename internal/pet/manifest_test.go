package pet

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"
)

// manifest is the part of sprites.json (version 4) that is measured from each mascot's own atlas.
type manifest struct {
	Version  string `json:"version"`
	Measured string `json:"measured_from"`
	Atlas    struct{ Columns, Rows, Cell int }
	Hitbox   struct {
		Foot   float64 `json:"foot_half_width_ratio"`
		Width  float64 `json:"body_width_ratio"`
		Height float64 `json:"body_height_ratio"`
		Scruff float64 `json:"scruff_grab_offset_y_ratio"`
	} `json:"hitbox"`
	Bob struct {
		Enabled bool `json:"enabled"`
		Px      int  `json:"px"`
	} `json:"head_counter_bob"`
	Frames []struct {
		ID      string     `json:"id"`
		Row     int        `json:"row"`
		Col     int        `json:"col"`
		Ground  bool       `json:"ground_aligned"`
		Offset  *int       `json:"ground_offset"`
		Tail    string     `json:"tail"`
		Root    []float64  `json:"tail_root"`
		Span    [2]float64 `json:"foot_span_x_ratio"`
		Crop    []float64  `json:"crop"`
		Anchor  []float64  `json:"anchor"`
		Contact []float64  `json:"contact"`
		Source  string     `json:"source"`
	} `json:"frames"`
	Animations map[string]struct {
		Frames []string `json:"frames"`
	} `json:"animations"`
}

// The frames drawn for the new moves (landing, curling up, peeking over an edge, reaching up, blinking).
var newFrames = []string{"land_squash_0", "land_recover_0", "curl_0", "curl_1", "peek_0", "peek_1", "reach_up_0", "reach_up_1", "yawn_1", "stretch_1", "blink_0", "look_up_0"}

func manifests(t *testing.T) map[string]manifest {
	t.Helper()
	out := map[string]manifest{}
	for _, m := range Mascots() {
		var s manifest
		if err := json.Unmarshal(m.Sprites, &s); err != nil {
			t.Fatal(err)
		}
		out[m.ID] = s
	}
	return out
}

// Every mascot's manifest is measured from its own atlas: the hash it names is that of the atlas beside it, each
// frame stands on the floor of its cell, and a tail is either drawn in the frame or drawn by the page, never both.
func TestManifestMeasured(t *testing.T) {
	for _, m := range Mascots() {
		s := manifests(t)[m.ID]
		atlas, err := assets.ReadFile(m.Atlas)
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(atlas)
		if s.Version != "4.0.0" || s.Measured != "atlas.webp#sha256:"+hex.EncodeToString(sum[:]) {
			t.Errorf("%s: version %q, measured from %q, the atlas is %x", m.ID, s.Version, s.Measured, sum)
		}
		if s.Atlas.Columns != 8 || s.Atlas.Rows != 11 || s.Atlas.Cell != 192 {
			t.Errorf("%s: atlas %+v", m.ID, s.Atlas)
		}
		if !s.Bob.Enabled || s.Bob.Px != 1 {
			t.Errorf("%s: head counter-bob %+v", m.ID, s.Bob)
		}
		cells, ids := map[[2]int]string{}, map[string]bool{}
		within := func(v []float64, n int) bool {
			if len(v) != n {
				return false
			}
			for _, x := range v {
				if x < 0 || x > 1 {
					return false
				}
			}
			return true
		}
		for _, f := range s.Frames {
			ids[f.ID] = true
			if other, ok := cells[[2]int{f.Row, f.Col}]; ok {
				t.Errorf("%s: %s and %s share a cell", m.ID, f.ID, other)
			}
			cells[[2]int{f.Row, f.Col}] = f.ID
			if f.Offset == nil || (f.Ground && *f.Offset != 0) {
				t.Errorf("%s/%s: stands %v px above the floor of its cell", m.ID, f.ID, f.Offset)
			}
			if !within(f.Crop, 4) || !within(f.Anchor, 2) || f.Crop[0] >= f.Crop[2] || f.Crop[1] >= f.Crop[3] {
				t.Errorf("%s/%s: crop %v, anchor %v", m.ID, f.ID, f.Crop, f.Anchor)
			}
			switch f.Tail {
			case "baked":
				if f.Root != nil {
					t.Errorf("%s/%s: its tail is in the picture, and it tells where the page should draw one", m.ID, f.ID)
				}
			case "procedural":
				if !within(f.Root, 2) {
					t.Errorf("%s/%s: tail root %v", m.ID, f.ID, f.Root)
				}
			default:
				t.Errorf("%s/%s: tail %q", m.ID, f.ID, f.Tail)
			}
			if strings.HasPrefix(f.ID, "walk_") && len(f.Contact) == 0 {
				t.Errorf("%s/%s: no paw on the ground", m.ID, f.ID)
			}
		}
		for _, id := range newFrames {
			if !ids[id] {
				t.Errorf("%s: no frame %s", m.ID, id)
			}
		}
		for name, want := range map[string]string{"land": "land_squash_0", "curl": "curl_1", "peek": "peek_0", "peek_alert": "peek_1", "reach": "reach_up_1", "blink": "blink_0", "yawn": "yawn_1", "stretch": "stretch_1"} {
			if !strings.Contains(strings.Join(s.Animations[name].Frames, ","), want) {
				t.Errorf("%s: animation %s does not use %s: %v", m.ID, name, want, s.Animations[name].Frames)
			}
		}
	}
}

// Kaptan Çapa's feet, tail roots and hitbox come from his own pixels, not copied from Felix's: his hat makes him
// taller, so his hitbox is, and frames drawn differently stand differently. Both walk on one skeleton, so those frames are left out.
func TestManifestOwnMeasure(t *testing.T) {
	all := manifests(t)
	f, k := all["felix"], all["kaptan_capa"]
	if k.Hitbox == f.Hitbox || k.Hitbox.Height <= f.Hitbox.Height {
		t.Errorf("hitbox: Felix %+v, Kaptan %+v", f.Hitbox, k.Hitbox)
	}
	same, others := 0, 0
	for i, fr := range k.Frames {
		if strings.HasPrefix(fr.ID, "walk_") {
			continue
		}
		others++
		if i < len(f.Frames) && fr.ID == f.Frames[i].ID && fr.Span == f.Frames[i].Span && fmtRoot(fr.Root) == fmtRoot(f.Frames[i].Root) {
			same++
		}
	}
	if same > others/2 {
		t.Errorf("%d of Kaptan's %d frames have Felix's feet and tail root", same, others)
	}
}

func fmtRoot(v []float64) string { b, _ := json.Marshal(v); return string(b) }
