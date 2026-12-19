package jsonui

import (
	"strings"
	"testing"
)

func TestEffAlphaMultipliesDownTheTree(t *testing.T) {
	root := &Control{Alpha: 0.5}
	mid := &Control{Alpha: 0.5, Parent: root}
	leaf := &Control{Alpha: 1, Parent: mid}
	if a := EffAlpha(leaf); a != 0.25 {
		t.Fatalf("alpha %v, want 0.25", a)
	}
	mid.Alpha = 3
	if a := EffAlpha(leaf); a != 1 {
		t.Fatalf("alpha %v, want clamped 1", a)
	}
	root.Alpha = 0
	if a := EffAlpha(leaf); a != 0 {
		t.Fatalf("alpha %v, want 0", a)
	}
}

func TestColorValueBoundAndNamed(t *testing.T) {
	c := &Control{Props: map[string]any{"color": []any{1.0, 0.0, 0.0}}, Bag: map[string]any{}}
	if LabelColor(c) != [3]uint8{255, 0, 0} {
		t.Fatal("plain color")
	}
	c.Bag["#color"] = []any{0.0, 1.0, 0.0}
	if LabelColor(c) != [3]uint8{0, 255, 0} {
		t.Fatal("bound #color must win")
	}
	d := &Control{Props: map[string]any{"color": "#tint"}, Bag: map[string]any{"#tint": []any{0.0, 0.0, 1.0}}}
	if LabelColor(d) != [3]uint8{0, 0, 255} {
		t.Fatal("color naming a property")
	}
}

func TestTexturePathTooLongIsDropped(t *testing.T) {
	c := &Control{Props: map[string]any{"texture": "textures/ui/a"}, Bag: map[string]any{"#texture": "textures/ui/b"}}
	if TexturePath(c) != "textures/ui/b" {
		t.Fatal("bound texture")
	}
	c.Bag["#texture"] = strings.Repeat("x", 1024)
	if TexturePath(c) != "textures/ui/a" {
		t.Fatal("a 1024-char bound path must be dropped")
	}
	c.Bag["#texture"] = strings.Repeat("x", 1023)
	if TexturePath(c) != strings.Repeat("x", 1023) {
		t.Fatal("1023 chars fit")
	}
}

func TestBoundTextSettings(t *testing.T) {
	c := &Control{Props: map[string]any{"font_scale_factor": 2.0}, Bag: map[string]any{}}
	if FontScale(c) != 2 {
		t.Fatal("own scale")
	}
	c.Bag["#font_scale_factor"] = 0.5
	if FontScale(c) != 0.5 {
		t.Fatal("bound #font_scale_factor must win")
	}
	c.Bag["#text_alignment"] = "right"
	if TextProp(c, "text_alignment") != "right" {
		t.Fatal("bound alignment")
	}
}

func TestEnabledInheritsAndBinds(t *testing.T) {
	root := &Control{Props: map[string]any{"enabled": false}, Bag: map[string]any{}}
	kid := &Control{Props: map[string]any{}, Bag: map[string]any{}, Parent: root}
	if Enabled(kid) {
		t.Fatal("a disabled parent disables its children")
	}
	root.Bag["#enabled"] = true
	if !Enabled(kid) {
		t.Fatal("a bound #enabled replaces the own value")
	}
	kid.Bag["#enabled"] = false
	if Enabled(kid) {
		t.Fatal("bound false")
	}
}

func TestSizeDanglingNumber(t *testing.T) {
	if ts := parseAxis("100"); len(ts) != 1 || ts[0].kind != kDefault {
		t.Fatalf("a bare number in a size string reads as default: %v", ts)
	}
	if ts := parseAxis("10 + 50%"); len(ts) != 1 || ts[0].kind != kPct || ts[0].v != 0.5 {
		t.Fatalf("the dangling 10 is dropped: %v", ts)
	}
	if ts := parseAxis(100.0); len(ts) != 1 || ts[0].kind != kPx || ts[0].v != 100 {
		t.Fatal("a JSON number is px")
	}
	if ts := parseAxis("446px"); len(ts) != 1 || ts[0].kind != kPx || ts[0].v != 446 {
		t.Fatal("px")
	}
	if ts := parseAxis("100% - 4px"); len(ts) != 2 || ts[1].v != -4 {
		t.Fatalf("terms %v", ts)
	}
}

func TestOffsetPercentXIsOwnSize(t *testing.T) {
	l := &Layout{}
	parent := &Control{Props: map[string]any{}, size: [2]float64{200, 100}, sizeOK: [2]bool{true, true}, Visible: true}
	k := &Control{Parent: parent, Visible: true, Props: map[string]any{"offset": []any{"50%x", "10% + 2px"}},
		size: [2]float64{40, 20}, sizeOK: [2]bool{true, true}}
	parent.Children = []*Control{k}
	if v := l.off(k, 0, parent); v != 20 {
		t.Fatalf("50%%x of own width 40 = 20, got %v", v)
	}
	if v := l.off(k, 1, parent); v != 12 {
		t.Fatalf("10%% of parent height + 2 = 12, got %v", v)
	}
}

func TestUsePriorityStackHidesWhatDoesNotFit(t *testing.T) {
	c := &Control{Type: "stack_panel", Props: map[string]any{"use_priority": true}, Bag: map[string]any{}, size: [2]float64{0, 50}}
	a := &Control{Name: "a", Props: map[string]any{"priority": 0.0}, size: [2]float64{0, 30}, Visible: true}
	b := &Control{Name: "b", Props: map[string]any{"priority": 2.0}, size: [2]float64{0, 30}, Visible: true}
	d := &Control{Name: "d", Props: map[string]any{"priority": 1.0}, size: [2]float64{0, 15}, Visible: true}
	got := priorityFit(c, []*Control{a, b, d}, 1)
	if len(got) != 2 || got[0] != a || got[1] != d || !b.PriorityHidden || c.Bag["b_invisible"] != true {
		t.Fatalf("kept %v", got)
	}
	c.size[1] = 100
	if got := priorityFit(c, []*Control{a, b, d}, 1); len(got) != 3 || b.PriorityHidden {
		t.Fatal("everything fits: nothing hidden")
	}
}

func TestLineStringRoundTrip(t *testing.T) {
	base := [3]uint8{255, 255, 255}
	for _, s := range []string{"plain", "§cred §lbold§r back", "§o§eit"} {
		r := Runs(s, base)
		back := Runs(LineString(r, base), base)
		if len(back) != len(r) {
			t.Fatalf("%q: %d runs, want %d", s, len(back), len(r))
		}
		for i := range r {
			if r[i] != back[i] {
				t.Fatalf("%q: run %d %v != %v", s, i, back[i], r[i])
			}
		}
	}
}
