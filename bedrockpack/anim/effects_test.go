package anim

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestEffects(t *testing.T) {
	l := NewLibrary()
	l.AddFile("a.json", []byte(`{"animations": {
		"animation.t.loop": {"loop": true, "animation_length": 1, "bones": {"arm": {"rotation": [90, 0, 0]}},
			"particle_effects": {"0.0": {"effect": "puff", "locator": "Tip"}, "0.5": [{"effect": "puff"}, {"effect": "missing"}]}}}}`))
	l.AddFile("c.json", []byte(`{"animation_controllers": {"controller.animation.t": {"initial_state": "a", "states": {
		"a": {"transitions": [{"b": "!q.is_on_ground"}]},
		"b": {"particle_effects": [{"effect": "glow"}], "transitions": [{"a": "q.is_on_ground"}]}}}}}`))
	src := &Source{
		Bones:      []BoneDef{{Name: "body"}, {Name: "arm", Parent: "body", Pivot: [3]float64{0, 16, 0}}},
		Animations: map[string]string{"l": "animation.t.loop", "c": "controller.animation.t"},
		Animate:    []json.RawMessage{json.RawMessage(`"l"`), json.RawMessage(`"c"`)},
		Effects:    map[string]string{"puff": "t:puff", "glow": "t:glow"},
		Locators:   map[string]Locator{"tip": {Bone: "arm", At: [3]float64{0, 32, 0}}},
	}
	m := NewModel(nil, src, l)
	if !m.Emits() {
		t.Fatal("emits nothing")
	}
	st := m.Rig().NewState(1)
	var got []string
	st.OnEffect = func(fx *Effect, on bool) {
		s := fx.ID + "@" + fx.Locator
		if !on {
			s = "stop " + s
		}
		got = append(got, s)
	}
	step := func(n int, want ...string) {
		t.Helper()
		got = nil
		for range n {
			st.Step(0.05)
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("got %q, want %q", got, want)
		}
	}
	st.In.OnGround = true
	step(1, "t:puff@tip")
	step(18, "t:puff@")
	step(6, "t:puff@tip")
	st.In.OnGround = false
	step(1, "t:glow@")
	st.In.OnGround = true
	step(1, "stop t:glow@")
	// The arm is turned a quarter about its pivot: its tip is a block before or behind it.
	if p := st.Point("tip"); p[1] < 0.99 || p[1] > 1.01 || p[2]*p[2] < 0.98 || p[2]*p[2] > 1.02 {
		t.Errorf("tip at %v", p)
	}
	if st.Clone().OnEffect != nil {
		t.Error("a look ahead starts effects")
	}
}
