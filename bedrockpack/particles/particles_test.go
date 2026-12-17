package particles

import (
	"image"
	"image/color"
	"testing"
)

// effect is an effect file with these components.
func effect(id, texture, components string) []byte {
	return []byte(`{"format_version": "1.10.0", "particle_effect": {"description": {"identifier": "` + id + `",
		"basic_render_parameters": {"material": "particles_alpha", "texture": "` + texture + `"}},
		"components": {` + components + `}, "events": {"boom": {"sequence": [{"particle_effect": {"effect": "t:child", "type": "emitter"}}]}}}}`)
}

func parse(t *testing.T, data []byte, tex func(string) image.Image) *Effect {
	t.Helper()
	e, ok := Parse(data, tex)
	if !ok {
		t.Fatal("not parsed")
	}
	return e
}

const point = `"minecraft:emitter_rate_instant": {"num_particles": 1}, "minecraft:emitter_lifetime_once": {"active_time": 0},
	"minecraft:particle_lifetime_expression": {"max_lifetime": 2}`

func TestParseColours(t *testing.T) {
	e := parse(t, effect("t:trail", "textures/particle/particles", point+`,
		"minecraft:particle_appearance_billboard": {"size": [0.225, 0.225], "uv": {"texture_width": 128, "texture_height": 128, "uv": [0, 0], "uv_size": [8, 8]}},
		"minecraft:particle_appearance_tinting": {"color": [0.9098039215686274, 0.19607843137254902, 0.23529411764705882, "1 - v.particle_age / v.particle_lifetime"]}`), nil)
	if e.Java != "dust" || e.Colour != 0xffe8323c || e.Size != 2 || e.Burst != 1 || e.Active != 0 || e.Note != "" {
		t.Errorf("trail: %+v", e)
	}
	e = parse(t, effect("t:fade", "textures/x", point+`, "minecraft:particle_appearance_tinting": {"color": {
		"interpolant": "v.particle_age / v.particle_lifetime", "gradient": {"0.0": "#FFFF0000", "1.0": "#0000FF"}}}`), nil)
	if r, b := e.Colour>>16&0xff, e.Colour2&0xff; e.Java != "dust_color_transition" || r < 0xa0 || b < 0xa0 {
		t.Errorf("fade: %s %x %x", e.Java, e.Colour, e.Colour2)
	}
	// No tint: the colour of the part of its texture it shows.
	img := image.NewNRGBA(image.Rect(0, 0, 16, 8))
	for i := range 8 * 16 {
		c := color.NRGBA{G: 200, A: 255}
		if i%16 >= 8 {
			c = color.NRGBA{B: 200, A: 255}
		}
		img.Set(i%16, i/16, c)
	}
	e = parse(t, effect("t:leaf", "textures/leaf", point+`, "minecraft:particle_appearance_billboard": {"size": [0.1, 0.1],
		"uv": {"texture_width": 16, "texture_height": 8, "uv": [8, 0], "uv_size": [8, 8]}}`), func(string) image.Image { return img })
	if e.Java != "dust" || e.Colour != 0xff0000c8 {
		t.Errorf("leaf: %+v", e)
	}
}

func TestParseVanilla(t *testing.T) {
	uv := func(u, v string) string {
		return point + `, "minecraft:particle_appearance_billboard": {"size": [0.1, 0.1], "uv": {"texture_width": 128, "texture_height": 128, "uv": [` + u + `, ` + v + `], "uv_size": [8, 8]}}`
	}
	for _, c := range []struct{ id, texture, components, want string }{
		{"t:a", "textures/particle/particles", uv("0", "40"), "heart"},
		{"t:b", "textures/particle/particles", uv("0", "24"), "small_flame"},
		{"t:c", "textures/blue_flame", point, "soul_fire_flame"},
		{"t:big_smoke", "textures/x", point, "smoke"},
		{"minecraft:heart_particle", "textures/x", point, "heart"},
	} {
		if e := parse(t, effect(c.id, c.texture, c.components), nil); e.Java != c.want || e.Note != "" {
			t.Errorf("%s: %s %q, want %s", c.id, e.Java, e.Note, c.want)
		}
	}
	if e := parse(t, effect("t:what", "textures/x", point), nil); e.Java != "poof" || e.Note == "" {
		t.Errorf("no match: %+v", e)
	}
}

func TestParseLimits(t *testing.T) {
	e := parse(t, effect("t:heavy", "textures/x", `"minecraft:emitter_rate_steady": {"spawn_rate": 100000, "max_particles": 100000},
		"minecraft:emitter_lifetime_looping": {"active_time": 1, "sleep_time": 0.5}, "minecraft:emitter_shape_sphere": {"radius": 1000},
		"minecraft:particle_initial_speed": "math.pow(10, 30)"`), nil)
	if e.Rate != MaxRate || !e.Loop || e.Active != 20 || e.Sleep != 10 || e.Spread[0] > maxReach {
		t.Errorf("heavy: %+v", e)
	}
	e = parse(t, effect("t:many", "textures/x", `"minecraft:emitter_rate_instant": {"num_particles": "1000"}`), nil)
	if e.Burst != MaxBurst {
		t.Errorf("many: %+v", e)
	}
	for _, bad := range []string{``, `[]`, `{}`, `{"particle_effect": {}}`} {
		if _, ok := Parse([]byte(bad), nil); ok {
			t.Errorf("%q parsed", bad)
		}
	}
	e = parse(t, effect("t:odd", "textures/x", `"minecraft:emitter_rate_instant": 3, "minecraft:particle_appearance_tinting": {"color": ["q.", 1]},
		"minecraft:emitter_shape_box": {"half_dimensions": "x"}`), nil)
	if e.Java == "" {
		t.Errorf("odd: %+v", e)
	}
}

func TestEmitters(t *testing.T) {
	up := parse(t, effect("t:up", "textures/smoke", `"minecraft:emitter_rate_steady": {"spawn_rate": 20, "max_particles": 100},
		"minecraft:emitter_lifetime_looping": {"active_time": 1}, "minecraft:emitter_shape_point": {"direction": [0, 1, 0]},
		"minecraft:particle_initial_speed": 2`), nil)
	if up.Velocity != [3]float64{0, 0.1, 0} {
		t.Errorf("velocity %v", up.Velocity)
	}
	parent := parse(t, effect("t:parent", "textures/x", `"minecraft:emitter_lifetime_events": {"creation_event": "boom"}`), nil)
	child := parse(t, effect("t:child", "textures/heart", point), nil)
	var shown map[string]int
	m := &Emitters{Set: Set{up.ID: up, parent.ID: parent, child.ID: child},
		Show: func(e *Effect, _ [3]float64, d Draw, _ uint32) { shown[e.ID] += max(d.Count, 1) }}
	run := func(ticks int) map[string]int {
		shown = map[string]int{}
		for range ticks {
			m.Tick()
		}
		return shown
	}
	here := func() ([3]float64, bool) { return [3]float64{}, true }

	m.Start("t:up", 1, "a", false, 0, here)
	if n := run(1000)["t:up"]; n < MaxActive-1 || n > MaxActive+1 {
		t.Errorf("a loop nothing stops: %d particles", n)
	}
	m.Start("t:up", 1, "a", true, 0, here)
	m.Start("t:up", 1, "a", true, 0, here) // the same again: not twice
	if n := run(1000)["t:up"]; n < 990 || n > 1010 {
		t.Errorf("held: %d particles", n)
	}
	m.Stop(2, nil)
	m.Stop(1, "a")
	if n := run(100)["t:up"]; n != 0 {
		t.Errorf("stopped: %d particles", n)
	}
	shown = map[string]int{}
	if !m.Start("t:parent", nil, nil, false, 0, here) || shown["t:child"] != 1 {
		t.Errorf("event: %v", shown)
	}
	if m.Start("t:none", nil, nil, false, 0, here) || !m.Start("minecraft:heart_particle", nil, nil, false, 0, here) {
		t.Error("names")
	}
}
