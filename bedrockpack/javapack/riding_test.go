package javapack

import (
	"encoding/json"
	"testing"
)

func TestHeldRiding(t *testing.T) {
	const expr = "c.owning_entity -> q.is_riding ? 0 : (c.is_first_person ? 0.5 : 1)"
	if v, ok := evalHeld(expr, false, false); v != 1 || !ok {
		t.Fatal("on foot", v, ok)
	}
	if v, ok := evalHeld(expr, false, true); v != 0 || !ok {
		t.Fatal("riding", v, ok)
	}
	g := &geometry{bones: []geoBone{{Name: "RightItem"}, {Name: "blade", Parent: "rightitem", Cubes: make([]geoCube, 1)}}}
	a := &attachable{animate: []string{"hold"}, animations: map[string]string{"hold": "h"}}
	for scale, want := range map[string]bool{`"` + expr + `"`: true, `1`: false, `0`: false} {
		b := &builder{anims: map[string]map[string]animBone{"h": {"rightitem": {Scale: json.RawMessage(scale)}}}}
		if got := b.hiddenRiding(a, g); got != want {
			t.Errorf("scale %s: hidden %v", scale, got)
		}
	}
	g.bones = append(g.bones, geoBone{Name: "other", Cubes: make([]geoCube, 1)})
	b := &builder{anims: map[string]map[string]animBone{"h": {"rightitem": {Scale: json.RawMessage(`"` + expr + `"`)}}}}
	if b.hiddenRiding(a, g) {
		t.Error("hidden although a bone is still drawn")
	}
}

func TestSoundFiles(t *testing.T) {
	out := SoundFiles([]byte(`{"format_version":"1.14.0","sound_definitions":{
		"a.wind":{"max_distance":48,"sounds":[{"name":"sounds/x/Wind","volume":0.5}, "sounds/missing"]},
		"ns:b":{"sounds":["sounds/x/wind"]}, "bad name":{"sounds":["sounds/x/wind"]}, "c":{"sounds":["sounds/missing"]}}}`),
		func(n string) ([]byte, bool) { return []byte("ogg"), n == "sounds/x/wind.ogg" })
	if len(out) != 3 || string(out["assets/delta/sounds/x/wind.ogg"]) != "ogg" {
		t.Fatalf("%q", out)
	}
	if got := string(out["assets/minecraft/sounds.json"]); got != `{"a.wind":{"sounds":[{"name":"delta:x/wind","volume":0.5,"attenuation_distance":48}]}}` {
		t.Error(got)
	}
	if got := string(out["assets/ns/sounds.json"]); got != `{"b":{"sounds":[{"name":"delta:x/wind"}]}}` {
		t.Error(got)
	}
}
