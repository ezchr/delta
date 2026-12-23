package javapack

import (
	"bytes"
	"encoding/gob"
	"image"
	"image/png"
	"reflect"
	"testing"

	"github.com/ezchr/delta/bedrockpack/anim"
)

// TestResultKept: a result read back from disk draws the same forms and sidebar, and keeps every
// table (encoding it again gives the same).
func TestResultKept(t *testing.T) {
	var buf bytes.Buffer
	png.Encode(&buf, image.NewNRGBA(image.Rect(0, 0, 4, 4)))
	files := map[string][]byte{"ui/server_form.json": []byte(testCustomUI)}
	for _, n := range []string{"bg", "on", "off", "knob"} {
		files["textures/ui/"+n+".png"] = buf.Bytes()
	}
	form := &Source{files: files}
	game, side := testSidePack(t)
	in := &Input{Packs: []*Source{form, side}, GameUI: game, DrawScreens: true, FormIcons: true}
	res, err := Convert(in)
	if err != nil {
		t.Fatal(err)
	}
	if res.Draw == nil || res.Side == nil {
		t.Fatalf("draw %v side %v: %v", res.Draw != nil, res.Side != nil, res.Stats.Missing)
	}
	b, err := EncodeResult(res)
	if err != nil {
		t.Fatal(err)
	}
	got, err := DecodeResult(b, func() ([]*Source, *Source) { return in.Packs, in.GameUI })
	if err != nil {
		t.Fatal(err)
	}
	b2, err := EncodeResult(got)
	var s1, s2 savedResult
	if err != nil || gob.NewDecoder(bytes.NewReader(b)).Decode(&s1) != nil || gob.NewDecoder(bytes.NewReader(b2)).Decode(&s2) != nil ||
		!reflect.DeepEqual(s1, s2) {
		t.Fatalf("encoded again, not the same: %v", err)
	}
	r1, r2 := *res, *got
	r1.Zip, r1.Draw, r1.Side, r2.Draw, r2.Side = nil, nil, nil, nil, nil
	// The HUD view is not kept: it is made again from the packs when read (DecodeResult).
	r1.hud, r2.hud = nil, nil
	for _, r := range []*Result{&r1, &r2} {
		if r.HudOverlay != nil {
			o := *r.HudOverlay
			o.eng, o.wants = nil, nil
			r.HudOverlay = &o
		}
	}
	if !reflect.DeepEqual(r1, r2) {
		t.Error("the kept result differs from the converted one")
	}
	if !reflect.DeepEqual(saveAtlas(res.Draw), saveAtlas(got.Draw)) || !reflect.DeepEqual(saveAtlas(res.Side.at), saveAtlas(got.Side.at)) {
		t.Error("the kept atlas tables differ")
	}
	d := &DrawData{Title: "T", Custom: []FormElementIn{{Type: "label", Text: "Hello"}, {Type: "toggle", Text: "On", On: true},
		{Type: "slider", Text: "Speed", Min: 0, Max: 4, Step: 1, Value: 2}}, Toggles: map[string]bool{}, Scroll: map[string]int{}}
	want, ok1 := res.Draw.LayoutForm(d)
	have, ok2 := got.Draw.LayoutForm(d)
	if ok1 != ok2 || !reflect.DeepEqual(res.Draw.Compile(want), got.Draw.Compile(have)) {
		t.Error("the kept atlas draws the form differently")
	}
	sd := &SideData{Title: "side:§6My Server", Lines: []SideLine{{"§a$5", "1"}}}
	v1, w1 := res.Side.View(sd)
	v2, w2 := got.Side.View(sd)
	if v1 == nil || w1 != w2 || !reflect.DeepEqual(v1, v2) {
		t.Errorf("the kept sidebar differs: %v %q / %q", v1 != nil, w1, w2)
	}
}

// TestResultAllKept: every field a Result holds is exported (gob keeps only those), but for the
// atlases, which are kept on their own.
func TestResultAllKept(t *testing.T) {
	seen := map[reflect.Type]bool{}
	var walk func(reflect.Type, string)
	walk = func(ty reflect.Type, at string) {
		if seen[ty] || ty == reflect.TypeOf(DrawAtlas{}) || ty == reflect.TypeOf(SideAtlas{}) || ty == reflect.TypeOf(HudView{}) {
			return
		}
		seen[ty] = true
		if ty == reflect.TypeOf(anim.Model{}) { // kept as its parts and source (anim.Model.GobEncode)
			walk(reflect.TypeOf(anim.Part{}), at)
			walk(reflect.TypeOf(anim.Source{}), at)
			return
		}
		switch ty.Kind() {
		case reflect.Pointer, reflect.Slice, reflect.Array:
			walk(ty.Elem(), at)
		case reflect.Map:
			walk(ty.Key(), at)
			walk(ty.Elem(), at)
		case reflect.Struct:
			for i := 0; i < ty.NumField(); i++ {
				f := ty.Field(i)
				if f.Type == reflect.TypeOf(&HudView{}) || f.Type == reflect.TypeOf(&hudWants{}) {
					continue // made again from the packs when read (DecodeResult), or empty then
				}
				if !f.IsExported() {
					t.Errorf("%s: %s.%s is not kept", at, ty, f.Name)
					continue
				}
				walk(f.Type, at+"."+f.Name)
			}
		case reflect.Interface, reflect.Func, reflect.Chan:
			t.Errorf("%s: %s cannot be kept", at, ty)
		}
	}
	walk(reflect.TypeOf(Result{}), "Result")
}
