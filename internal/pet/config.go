package pet

import (
	"cmp"
	"encoding/json"
	"slices"
)

// Config is the mascot's settings, kept in Rıhtım's settings file as "pet". A key that is missing there has its
// default. Its names are the ones of testdata/pet_config.example.json.
type Config struct {
	Enabled   bool        `json:"enabled"`
	Mascot    string      `json:"selected_mascot"`
	Size      int         `json:"size_px"`
	Opacity   float64     `json:"opacity"`
	Calmness  string      `json:"calmness"` // subtle, normal or playful; the page puts its times in Movement
	Movement  Movement    `json:"movement"`
	Behaviors Behaviors   `json:"behaviors"`
	Interact  Interaction `json:"interaction"`
	Reactions Reactions   `json:"reactions"`
	Ground    Ground      `json:"ground_physics"`
}

// Movement is how it walks and jumps.
type Movement struct {
	Wander      bool    `json:"wander_enabled"`
	WalkSpeed   float64 `json:"walk_speed_px_per_sec"` // at the default size
	IdleMin     float64 `json:"min_idle_sec"`
	IdleMax     float64 `json:"max_idle_sec"`
	Jump        bool    `json:"jump_enabled"`
	JumpMin     float64 `json:"jump_interval_min_sec"`
	JumpMax     float64 `json:"jump_interval_max_sec"`
	JumpReach   float64 `json:"max_jump_distance_px"`
	JumpArc     float64 `json:"jump_arc_height_px"`
	FollowMouse bool    `json:"follow_mouse_enabled"`
}

// Behaviors are getting tired and sleeping, and stretching.
type Behaviors struct {
	Fatigue    bool    `json:"fatigue_enabled"`
	SleepAfter float64 `json:"sleep_after_active_sec"`
	SleepMin   float64 `json:"sleep_duration_min_sec"`
	SleepMax   float64 `json:"sleep_duration_max_sec"`
	Stretch    bool    `json:"stretch_enabled"`
	StretchMin float64 `json:"stretch_interval_min_sec"`
	StretchMax float64 `json:"stretch_interval_max_sec"`
	YawnFirst  bool    `json:"yawn_before_sleep"`
}

// Interaction is what the mouse does with it, and when it comes back once sent away.
type Interaction struct {
	Drag          bool    `json:"drag_and_drop_enabled"`
	Gravity       float64 `json:"gravity_px_per_sec2"`
	DoubleClick   bool    `json:"double_click_to_hide"`
	Reappear      bool    `json:"reappear_on_idle_enabled"`
	ReappearAfter float64 `json:"reappear_after_idle_sec"`
	AlertOpensLog bool    `json:"click_on_alert_opens_logs"`
}

// Reactions are what of the containers it minds.
type Reactions struct {
	Enabled  bool    `json:"enabled"`
	Error    bool    `json:"on_container_error"`
	Good     bool    `json:"on_container_healthy_or_started"`
	Work     bool    `json:"on_image_pull_or_build"`
	Cooldown float64 `json:"reaction_cooldown_sec"`
}

// Ground is what it may stand on.
type Ground struct {
	Margin   float64 `json:"surface_edge_margin_px"`
	MinWidth float64 `json:"min_surface_width_px"`
}

// Default is the settings before anything was changed.
func Default() Config {
	r, _ := load()
	return Config{
		Enabled: true, Mascot: r.Default, Size: 48, Opacity: .96, Calmness: "subtle",
		Movement:  Movement{Wander: true, WalkSpeed: 38, IdleMin: 5, IdleMax: 16, Jump: true, JumpMin: 14, JumpMax: 35, JumpReach: 280, JumpArc: 46, FollowMouse: true},
		Behaviors: Behaviors{Fatigue: true, SleepAfter: 180, SleepMin: 25, SleepMax: 75, Stretch: true, StretchMin: 45, StretchMax: 110, YawnFirst: true},
		Interact:  Interaction{Drag: true, Gravity: 1450, DoubleClick: true, Reappear: true, ReappearAfter: 10, AlertOpensLog: true},
		Reactions: Reactions{Enabled: true, Error: true, Good: true, Work: true, Cooldown: 8},
		Ground:    Ground{Margin: 6, MinWidth: 56},
	}
}

// Within is c with every value in its range; an unknown name is the default's.
func (c Config) Within() Config {
	d := Default()
	if !slices.ContainsFunc(Mascots(), func(m Mascot) bool { return m.ID == c.Mascot }) {
		c.Mascot = d.Mascot
	}
	if !slices.Contains([]string{"subtle", "normal", "playful"}, c.Calmness) {
		c.Calmness = d.Calmness
	}
	clamp(&c.Size, 32, 80)
	clamp(&c.Opacity, .3, 1)
	m, b := &c.Movement, &c.Behaviors
	clamp(&m.WalkSpeed, 10, 200)
	between(&m.IdleMin, &m.IdleMax, .5, 600)
	between(&m.JumpMin, &m.JumpMax, 1, 3600)
	clamp(&m.JumpReach, 60, 600)
	clamp(&m.JumpArc, 10, 120)
	clamp(&b.SleepAfter, 10, 3600)
	between(&b.SleepMin, &b.SleepMax, 5, 3600)
	between(&b.StretchMin, &b.StretchMax, 5, 3600)
	clamp(&c.Interact.Gravity, 200, 5000)
	clamp(&c.Interact.ReappearAfter, 3, 3600)
	clamp(&c.Reactions.Cooldown, 0, 600)
	clamp(&c.Ground.Margin, 0, 20)
	clamp(&c.Ground.MinWidth, 32, 400)
	return c
}

func clamp[T cmp.Ordered](v *T, lo, hi T) { *v = min(max(*v, lo), hi) }

// between puts both ends in the range, the greater one last.
func between(a, b *float64, lo, hi float64) {
	clamp(a, lo, hi)
	clamp(b, *a, hi)
}

// UnmarshalJSON reads over the defaults, so that a file from before a setting existed has it as new ones do.
func (c *Config) UnmarshalJSON(data []byte) error {
	type plain Config
	p := plain(Default())
	if err := json.Unmarshal(data, &p); err != nil {
		return err
	}
	*c = Config(p).Within()
	return nil
}
