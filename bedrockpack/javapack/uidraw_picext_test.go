package javapack

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"testing"
)

func TestPicturePrecedence(t *testing.T) {
	if trimPicExt("textures/ui/A.JPEG") != "textures/ui/A" || trimPicExt("x.jpg") != "x" || trimPicExt("x.tga") != "x" {
		t.Fatal("trim")
	}
	if !(picRank(".tga") < picRank(".png") && picRank(".png") < picRank(".jpg") && picRank(".json") == -1) {
		t.Fatal("rank")
	}
}

func TestJpegTextureDecodes(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 4, 3))
	for i := range img.Pix {
		img.Pix[i] = 200
	}
	img.Set(0, 0, color.RGBA{0, 0, 0, 255})
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, nil); err != nil {
		t.Fatal(err)
	}
	tex := &uiTexture{data: buf.Bytes(), rank: picRank(".jpg") + 1}
	d := tex.decode()
	if d == nil || d.Bounds().Dx() != 4 || d.Bounds().Dy() != 3 {
		t.Fatal("jpeg texture not decoded")
	}
	w, h, ok := engineTextures{lib: &uiLib{textures: map[string]*uiTexture{"textures/ui/j": tex}}}.Size("textures/ui/j.jpg")
	if !ok || w != 4 || h != 3 {
		t.Fatalf("size %d %d %v", w, h, ok)
	}
}

func TestPictureStackOrder(t *testing.T) {
	low := &Source{files: map[string][]byte{"textures/ui/a.png": []byte("lowpng"), "textures/ui/b.png": []byte("bpng"), "textures/ui/b.tga": []byte("btga")}}
	high := &Source{files: map[string][]byte{"textures/ui/a.jpg": []byte("highjpg")}}
	lib := loadUILibOn(nil, []*Source{low, high})
	if a := lib.textures["textures/ui/a"]; a == nil || string(a.bytes()) != "highjpg" {
		t.Fatal("the top pack that has the path gives the picture, whatever its extension")
	}
	if b := lib.textures["textures/ui/b"]; b == nil || !b.tga {
		t.Fatal("inside one pack .tga comes before .png")
	}
}

func TestNearestPictureKeepsShape(t *testing.T) {
	pi := &plainInfo{sizes: map[[2]int][]bandPiece{
		{482, 72}: {{g: glyphRef{r: 'a', advance: 482}}},
		{230, 67}: {{g: glyphRef{r: 'b', advance: 230}}},
	}}
	es := plainEmits(pi, DrawImage{Tex: "t", X: 0, Y: 0, W: 247, H: 72}, 0, true)
	if len(es) == 0 || es[0].text != "b" {
		t.Fatal("a fitted 247x72 picture must take the 230x67 one of its shape, not the 482x72 rect one")
	}
}
