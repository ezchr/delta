package javapack

import (
	"bytes"
	"image"
	"image/png"
	"sort"
	"strings"

	"github.com/ezchr/delta/bedrockpack/particles"
)

// particles reads the packs' particle effects (particles/*.json): later packs win.
func (b *builder) particles() {
	b.res.Particles = particles.Set{}
	pictures := map[string]image.Image{}
	find := func(p string) image.Image {
		img, done := pictures[p]
		if !done {
			if data, tga, ok := b.findTexture(p); ok {
				if data, _, err := toPNG(data, tga); err == nil {
					img, _ = png.Decode(bytes.NewReader(data))
				}
			}
			pictures[p] = img
		}
		return img
	}
	for _, s := range b.in.Packs {
		for _, n := range s.Files("particles/") {
			if !strings.HasSuffix(n, ".json") {
				continue
			}
			f, _ := s.File(n)
			if e, ok := particles.Parse(stripJSON(f), find); ok {
				b.res.Particles[e.ID] = e
			} else {
				b.unplaced = append(b.unplaced, "particle effect file "+n+": not readable")
			}
		}
	}
	for _, id := range sortedKeys(b.res.Particles) {
		if note := b.res.Particles[id].Note; note != "" {
			b.unplaced = append(b.unplaced, "particle effect "+id+": "+note)
		}
	}
	b.res.Stats.Particles = len(b.res.Particles)
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
