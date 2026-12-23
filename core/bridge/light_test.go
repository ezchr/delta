package bridge

import (
	"testing"
	"time"

	"github.com/df-mc/dragonfly/server/block/cube"
	"github.com/df-mc/dragonfly/server/world/chunk"
	"github.com/ezchr/go-mcjava/version"
)

// TestLightBorders: light crosses a chunk's border, diagonally too; a column sent before its neighbour is
// queued again when that brings it light.
func TestLightBorders(t *testing.T) {
	p, _ := soundPlayer(t, version.Newest)
	p.world = newWorld(p.rem.pal, 0)
	w := p.world
	lamp := w.pal.ServerToIndex(uint32(rid(t, p, "minecraft:glowstone")))
	stone := w.pal.ServerToIndex(uint32(rid(t, p, "minecraft:stone")))
	put := func(x, z int32) *column {
		c := chunk.New(w.reg, w.r)
		for i := 0; i < 256; i++ { // a roof: dark below
			c.SetBlock(uint8(i&15), 100, uint8(i>>4), 0, stone)
		}
		col := &column{c: c, be: map[cube.Pos]map[string]any{}, queued: true, since: time.Now()}
		w.cols[ChunkPos{x, z}] = col
		return col
	}
	mid := put(0, 0)
	if w.light(ChunkPos{0, 0}) {
		t.Fatal("complete without neighbours")
	}
	mid.fillLight(ChunkPos{0, 0})
	mid.sent, mid.queued = true, false
	for x := int32(-1); x <= 1; x++ {
		for z := int32(-1); z <= 1; z++ {
			if x != 0 || z != 0 {
				put(x, z)
			}
		}
	}
	w.cols[ChunkPos{1, 0}].c.SetBlock(0, 60, 8, 0, lamp)
	w.cols[ChunkPos{-1, -1}].c.SetBlock(15, 60, 15, 0, lamp)
	w.light(ChunkPos{1, 0})
	if !mid.queued {
		t.Fatal("not sent again with the neighbour's light")
	}
	if !w.light(ChunkPos{0, 0}) {
		t.Fatal("not complete")
	}
	get := func(x, y, z byte) uint8 { return mid.c.SubChunk(int16(y)).BlockLight(x, y&15, z) }
	if a, b, c := get(15, 60, 8), get(10, 60, 8), get(0, 60, 0); a != 14 || b != 9 || c != 13 {
		t.Fatal("light at the border, inside and at the corner:", a, b, c)
	}
}

// BenchmarkLight is the cost of a column with its corners.
func BenchmarkLight(b *testing.B) {
	t := &testing.T{}
	p, _ := soundPlayer(t, version.Newest)
	stone := uint32(1)
	for i := 0; i < b.N; i++ {
		w := newWorld(p.rem.pal, 0)
		for x := int32(0); x < 10; x++ {
			for z := int32(0); z < 10; z++ {
				c := chunk.New(w.reg, w.r)
				for j := 0; j < 256; j++ {
					for y := int16(-64); y < 60+int16(j*7%13); y++ {
						if (int(y)+j)%5 != 0 {
							c.SetBlock(uint8(j&15), y, uint8(j>>4), 0, stone)
						}
					}
				}
				w.cols[ChunkPos{x, z}] = &column{c: c}
			}
		}
		b.StartTimer()
		for pos := range w.cols {
			w.light(pos)
		}
		b.StopTimer()
	}
}
