package javapack

import (
	"bytes"
	"image"
	"image/png"
	"testing"
)

func TestDropUnassigned(t *testing.T) {
	for in, want := range map[string]string{
		"serp.sprite﬐":  "serp.sprite",
		"Pokédrock﬐ §ab": "Pokédrock §ab",
		" icon":         " icon", // private use: a pack's glyph sheet
		"plain":               "plain",
	} {
		if got := DropUnassigned(in); got != want {
			t.Errorf("DropUnassigned(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestDrawPackPicturesAnywhere: a screen's pictures may be anywhere in the pack (Pokédrock's
// "pokedrock/ui/start_data"), a label at font scale 0 is not drawn (a button's name kept as
// data), and characters Unicode has not assigned are left out of the text.
func TestDrawPackPicturesAnywhere(t *testing.T) {
	var buf bytes.Buffer
	png.Encode(&buf, image.NewNRGBA(image.Rect(0, 0, 4, 4)))
	ui := `{"namespace":"server_form","custom_form":{"type":"panel","size":[200,100],"controls":[
	 {"bg":{"type":"image","texture":"pokedrock/ui/bg","size":["100%","100%"]}},
	 {"hidden":{"type":"label","text":"serp.sprite","font_scale_factor":0,"size":[100,10]}},
	 {"shown":{"type":"label","text":"Oak﬐","size":[100,10],"offset":[0,20]}}]}}`
	lib := loadUILib([]*Source{{files: map[string][]byte{"ui/server_form.json": []byte(ui), "pokedrock/ui/bg.png": buf.Bytes()}}})
	dl, ok := lib.layoutAt(&DrawData{Title: "T", Custom: []FormElementIn{}, Toggles: map[string]bool{}, Scroll: map[string]int{}}, 1)
	if !ok {
		t.Fatalf("not drawn: %v", dl.Missing)
	}
	if len(dl.Images) != 1 || dl.Images[0].Tex != "pokedrock/ui/bg" {
		t.Errorf("images %+v, want pokedrock/ui/bg", dl.Images)
	}
	var texts []string
	for _, tx := range dl.Texts {
		texts = append(texts, tx.Text)
	}
	if len(texts) != 1 || texts[0] != "Oak" {
		t.Errorf("texts %q, want [Oak]", texts)
	}
}
