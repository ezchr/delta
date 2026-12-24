package javapack

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"testing"
)

// Every kind of picture comes out with the same pixels, clear ones' colour dropped when asked.
func TestOptimizePNG(t *testing.T) {
	shapes := map[string]func(x, y int) color.NRGBA{
		"one":     func(x, y int) color.NRGBA { return color.NRGBA{9, 8, 7, 255} },
		"two":     func(x, y int) color.NRGBA { return color.NRGBA{255, 255, 255, uint8((x + y) % 2 * 255)} },
		"four":    func(x, y int) color.NRGBA { return color.NRGBA{uint8(x % 4), 0, 0, 200} },
		"sixteen": func(x, y int) color.NRGBA { return color.NRGBA{uint8(x % 16), 1, 2, 255} },
		"many":    func(x, y int) color.NRGBA { return color.NRGBA{uint8(x), uint8(y), uint8(x * y), uint8(x + y)} },
		"opaque":  func(x, y int) color.NRGBA { return color.NRGBA{uint8(x * 3), uint8(y * 5), uint8(x + y), 255} },
		"grey":    func(x, y int) color.NRGBA { v := uint8(x*7 + y*13); return color.NRGBA{v, v, v, 255} },
		"hidden":  func(x, y int) color.NRGBA { return color.NRGBA{uint8(x * 9), uint8(y * 7), 3, uint8(x % 3 * 120)} },
	}
	for name, at := range shapes {
		for _, size := range []image.Point{{1, 1}, {7, 5}, {33, 64}, {300, 41}} {
			img := image.NewNRGBA(image.Rectangle{Max: size})
			for y := range size.Y {
				for x := range size.X {
					img.SetNRGBA(x, y, at(x, y))
				}
			}
			var buf bytes.Buffer
			if err := png.Encode(&buf, img); err != nil {
				t.Fatal(err)
			}
			for _, clear := range []bool{false, true} {
				out := optimizePNG(buf.Bytes(), clear)
				if len(out) > buf.Len() {
					t.Errorf("%s %v: bigger", name, size)
				}
				got, err := png.Decode(bytes.NewReader(out))
				if err != nil {
					t.Fatalf("%s %v: %v", name, size, err)
				}
				if got.Bounds().Size() != size {
					t.Fatalf("%s %v: size %v", name, size, got.Bounds())
				}
				for y := range size.Y {
					for x := range size.X {
						want := img.NRGBAAt(x, y)
						g := color.NRGBAModel.Convert(got.At(x, y)).(color.NRGBA)
						if clear && want.A == 0 {
							// Cleared, unless the picture was kept as it was.
							if g.A != 0 {
								t.Fatalf("%s %v at %d,%d: alpha %d", name, size, x, y, g.A)
							}
							continue
						}
						if g != want && !(want.A == 0 && g.A == 0 && !clear && g == color.NRGBA{}) {
							t.Fatalf("%s %v clear=%v at %d,%d: %v, want %v", name, size, clear, x, y, g, want)
						}
					}
				}
			}
		}
	}
}
