package javapack

import (
	"encoding/json"
	"image"
)

// Animated textures: Bedrock's textures/flipbook_textures.json names a texture whose frames are
// below each other. Java plays such a strip when a .png.mcmeta file next to it says so, for the
// textures of its block and item atlases.

type flipbook struct {
	ticks  int
	blend  bool
	frames []int
}

func (b *builder) readFlipbooks(s *Source) {
	var list []json.RawMessage
	if !s.readJSON("textures/flipbook_textures.json", &list) {
		return
	}
	for _, raw := range list {
		var e struct {
			Texture string          `json:"flipbook_texture"`
			Ticks   float64         `json:"ticks_per_frame"`
			Frames  json.RawMessage `json:"frames"`
			Blend   *bool           `json:"blend_frames"`
		}
		if json.Unmarshal(raw, &e) != nil || e.Texture == "" {
			continue
		}
		f := flipbook{ticks: max(1, int(e.Ticks)), blend: e.Blend == nil || *e.Blend}
		_ = json.Unmarshal(e.Frames, &f.frames) // a list, or absent
		if b.flips == nil {
			b.flips = map[string]flipbook{}
		}
		b.flips[iconKey(e.Texture)] = f
	}
}

// isStrip reports whether a texture is square frames below each other.
func isStrip(size image.Point) bool { return size.X > 0 && size.Y > size.X && size.Y%size.X == 0 }

// flipMeta is the .mcmeta of the texture at Bedrock path p, nil when it is not animated.
func (b *builder) flipMeta(dir, p string, size image.Point) []byte {
	f, ok := b.flips[iconKey(p)]
	if !ok || !isStrip(size) || dir != "block" && dir != "item" {
		return nil
	}
	a := map[string]any{"frametime": f.ticks}
	if f.blend {
		a["interpolate"] = true
	}
	var frames []int
	for _, i := range f.frames {
		if i >= 0 && i < size.Y/size.X { // a client refuses a frame that is not there
			frames = append(frames, i)
		}
	}
	if len(frames) > 0 {
		a["frames"] = frames
	}
	data, _ := json.Marshal(map[string]any{"animation": a})
	return data
}
