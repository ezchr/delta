package javapack

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io"
	"strings"
	"testing"
)

func TestHudOverlay(t *testing.T) {
	src, err := ReadDir("testdata/hudpack")
	if err != nil {
		t.Fatal(err)
	}
	res, err := Convert(&Input{Packs: []*Source{src}})
	if err != nil {
		t.Fatal(err)
	}
	ov := res.HudOverlay
	if ov == nil {
		t.Fatal("no overlay")
	}
	for _, r := range ov.Report {
		t.Log(r)
	}
	if len(ov.Elems) != 6 {
		t.Fatalf("elements %d, want 6: %+v", len(ov.Elems), ov.Elems)
	}
	files := map[string][]byte{}
	zr, err := zip.NewReader(bytes.NewReader(res.Zip), int64(len(res.Zip)))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range zr.File {
		rc, _ := f.Open()
		files[f.Name], _ = io.ReadAll(rc)
		rc.Close()
	}
	for _, n := range []string{"assets/minecraft/shaders/core/text.vsh", "delta_hud_26_3/assets/minecraft/shaders/core/text.vsh",
		"delta_hud_26_4/assets/minecraft/shaders/core/text.vsh", "assets/delta/font/hud/space.json"} {
		if !strings.Contains(string(files[n]), "") || files[n] == nil {
			t.Errorf("missing %s", n)
		}
	}
	if !strings.Contains(string(files["delta_hud_26_4/assets/minecraft/shaders/core/text.vsh"]), "deltaHud(deltaPos, deltaAlpha)") {
		t.Error("shader not patched")
	}
	var meta map[string]any
	json.Unmarshal(files["pack.mcmeta"], &meta)
	if meta["overlays"] == nil {
		t.Error("no overlays in pack.mcmeta")
	}
	// No title yet: the static texts and pictures only.
	g := HudGlobals{}
	p0 := ov.Pieces(g, "")
	g["#hud_title_text_string"] = "fps:60"
	g["#hud_actionbar_text_string"] = "coins:125"
	p1 := ov.Pieces(g, "hello")
	var all strings.Builder
	for _, p := range p1 {
		all.WriteString(p.Text)
	}
	if !strings.Contains(all.String(), "FPS: 60") || !strings.Contains(all.String(), "125") || len(p1) <= len(p0) {
		t.Errorf("pieces: %q", all.String())
	}
	if ov.Panels == nil || ov.Panels[0] != "coins:" {
		t.Errorf("panels %v", ov.Panels)
	}
	t.Log(string(files["assets/minecraft/shaders/core/text.vsh"]))
}

func TestHudSpace(t *testing.T) {
	for _, n := range []int{0, 1, -1, 37, -1000, 16000} {
		s := 0
		for _, r := range HudSpace(n) {
			switch {
			case r >= 0xE200:
				s -= 1 << (r - 0xE200)
			default:
				s += 1 << (r - 0xE100)
			}
		}
		if s != n {
			t.Errorf("HudSpace(%d) = %d", n, s)
		}
	}
	if _, w := HudText("§lab"); w != 2*6+2 {
		t.Errorf("bold width %d", w)
	}
}

func TestHudOverlayOldClients(t *testing.T) {
	src, err := ReadDir("testdata/hudpack")
	if err != nil {
		t.Fatal(err)
	}
	res, err := Convert(&Input{Packs: []*Source{src}, OldClients: true})
	if err != nil {
		t.Fatal(err)
	}
	if res.HudOverlay == nil || len(res.HudOverlay.Elems) != 6 {
		t.Fatal("no overlay for old clients")
	}
	zr, _ := zip.NewReader(bytes.NewReader(res.Zip), int64(len(res.Zip)))
	got := map[string]string{}
	for _, f := range zr.File {
		rc, _ := f.Open()
		b, _ := io.ReadAll(rc)
		rc.Close()
		got[f.Name] = string(b)
	}
	for _, n := range []string{"assets/minecraft/shaders/core/rendertype_text.vsh", "delta_hud_1_21_6/assets/minecraft/shaders/core/rendertype_text.vsh",
		"delta_hud_1_21_9/assets/minecraft/shaders/core/rendertype_text.vsh", "delta_hud_26_1/assets/minecraft/shaders/core/rendertype_text.vsh",
		"delta_hud_26_2/assets/minecraft/shaders/core/text.vsh"} {
		if !strings.Contains(got[n], "deltaHud(deltaPos, deltaAlpha)") {
			t.Errorf("%s not patched", n)
		}
	}
	if !strings.Contains(got["pack.mcmeta"], `"formats":[56,68]`) {
		t.Errorf("pack.mcmeta %s", got["pack.mcmeta"])
	}
}
