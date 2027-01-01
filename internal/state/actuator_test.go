package state

import (
	"encoding/json"
	"testing"
)

// The parts of what was added to a service, one written before there were any among them.
func TestActuatorParts(t *testing.T) {
	var none *Actuator
	if none.Has(ActuatorPart) || none.Without(DocsPart) != nil {
		t.Error("nothing was added")
	}
	var old Actuator
	if err := json.Unmarshal([]byte(`{"image":"i","command":["java"]}`), &old); err != nil {
		t.Fatal(err)
	}
	if !old.Has(ActuatorPart) || old.Has(DocsPart) || old.Without(ActuatorPart) != nil || old.Without(DocsPart) == nil {
		t.Error("an Actuator alone")
	}
	both := &Actuator{Image: "i", Parts: map[string][]string{ActuatorPart: {"a.jar", "shared.jar"}, DocsPart: {"d.jar", "shared.jar"}}}
	left := both.Without(ActuatorPart)
	if left == nil || left.Has(ActuatorPart) || !left.Has(DocsPart) || left.Uses("a.jar") || !left.Uses("shared.jar") || !both.Has(ActuatorPart) {
		t.Errorf("%+v of %+v", left, both)
	}
	if left.Without(DocsPart) != nil {
		t.Error("nothing is left")
	}
}
