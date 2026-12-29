package pet

import (
	"encoding/json"
	"os"
	"testing"
)

// The example the settings were designed with is what a new installation has.
func TestDefaultIsTheExample(t *testing.T) {
	data, err := os.ReadFile("testdata/pet_config.example.json")
	if err != nil {
		t.Fatal(err)
	}
	var c Config
	if err := json.Unmarshal(data, &c); err != nil {
		t.Fatal(err)
	}
	if c != Default() {
		t.Errorf("the example is\n%+v, the default\n%+v", c, Default())
	}
	if Default().Within() != Default() {
		t.Error("the default is not within its own ranges")
	}
}

func TestConfigReadAndWritten(t *testing.T) {
	want := Default()
	want.Enabled, want.Mascot, want.Size, want.Calmness = false, "kaptan_capa", 64, "playful"
	want.Movement.FollowMouse, want.Interact.ReappearAfter = false, 25
	data, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	var got Config
	if err := json.Unmarshal(data, &got); err != nil || got != want {
		t.Errorf("%v\n%+v, want\n%+v", err, got, want)
	}
}

func TestConfigWithin(t *testing.T) {
	cases := map[string]struct {
		in     string
		change func(*Config)
	}{
		"nothing said":       {`{}`, func(*Config) {}},
		"one key":            {`{"movement":{"jump_enabled":false}}`, func(c *Config) { c.Movement.Jump = false }},
		"too small":          {`{"size_px":3,"interaction":{"reappear_after_idle_sec":-1}}`, func(c *Config) { c.Size, c.Interact.ReappearAfter = 32, 3 }},
		"too large":          {`{"size_px":900,"opacity":7}`, func(c *Config) { c.Size, c.Opacity = 80, 1 }},
		"unknown names":      {`{"selected_mascot":"dog","calmness":"wild"}`, func(*Config) {}},
		"ends the other way": {`{"movement":{"jump_interval_min_sec":60,"jump_interval_max_sec":20}}`, func(c *Config) { c.Movement.JumpMin, c.Movement.JumpMax = 60, 60 }},
	}
	for name, c := range cases {
		want, got := Default(), Config{}
		c.change(&want)
		if err := json.Unmarshal([]byte(c.in), &got); err != nil || got != want {
			t.Errorf("%s: %v\n%+v, want\n%+v", name, err, got, want)
		}
	}
	if err := json.Unmarshal([]byte(`{"size_px":"big"}`), new(Config)); err == nil {
		t.Error("a size that is no number is taken")
	}
}
