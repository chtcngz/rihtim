package main

import (
	"testing"

	"github.com/chtcngz/rihtim/internal/pet"
)

// The mascot's settings are in the settings file and the next start's page gets them; before a change there are none.
func TestPetKept(t *testing.T) {
	settingsHome(t)
	a := &App{settings: loadSettings()}
	if got := servedPrefs(t, a).Pet; got != nil {
		t.Errorf("a mascot nobody changed has settings: %+v", got)
	}
	want := pet.Default()
	want.Mascot, want.Size, want.Movement.FollowMouse = "kaptan_capa", 64, false
	sent := want
	sent.Opacity = 9
	want.Opacity = 1
	a.SetPet(sent)
	if got := servedPrefs(t, &App{settings: loadSettings()}).Pet; got == nil || *got != want {
		t.Errorf("the next start gets %+v, want %+v", got, want)
	}
}
