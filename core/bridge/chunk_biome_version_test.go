package bridge

import (
	"testing"

	jchunk "github.com/ezchr/go-mcjava/chunk"
	"github.com/ezchr/go-mcjava/version"
	"github.com/ezchr/go-mcjava/wire"
)

// TestChunkBiomesPerProtocol encodes a section with several biomes with the player's encoder for
// each client version and decodes it as that client would: 26.4 (778) per-block biomes, 26.3
// (777) and 26.2 (776) biome cells, with their light mask forms.
func TestChunkBiomesPerProtocol(t *testing.T) {
	for _, proto := range []int32{776, 777, 778} {
		v := version.ByProtocol(proto)
		if v == nil {
			t.Fatalf("no version %d", proto)
		}
		p := &Player{}
		p.java = &JavaConn{ver: v}
		var col jchunk.Column
		col.Sections = make([]jchunk.Section, 1)
		sec := &col.Sections[0]
		for i := range sec.Biomes {
			sec.Biomes[i] = uint32(i % 5)
		}
		col.SkyLight = make([]jchunk.Light, 3)
		col.BlockLight = make([]jchunk.Light, 3)
		w := &wire.Writer{}
		if err := p.javaEncoder().Encode(w, &col); err != nil {
			t.Fatalf("%d: encode: %v", proto, err)
		}
		dec := jchunk.NewDecoder(v.BlockStates, v.Biomes)
		dec.SetProtocol(proto)
		var got jchunk.Column
		r := wire.NewReader(w.B)
		if err := dec.Decode(r, &got); err != nil {
			t.Fatalf("%d: decode: %v", proto, err)
		}
		if r.Len() != 0 {
			t.Fatalf("%d: %d bytes left after decode", proto, r.Len())
		}
		if len(got.Sections) != 1 || got.Sections[0].Biomes != sec.Biomes {
			t.Fatalf("%d: biomes differ after round trip", proto)
		}
		if proto >= 778 && len(got.Sections[0].BlockBiomes) != jchunk.SectionBlocks {
			t.Fatalf("%d: no per-block biomes", proto)
		}
	}
}
