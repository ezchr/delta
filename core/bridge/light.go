package bridge

import (
	"time"

	"github.com/df-mc/dragonfly/server/world/chunk"
)

// Light: a Bedrock server sends none and a Java client takes a chunk's light as it is sent, so light that
// stops at a chunk's border shows as a hard edge. Each column is lit on its own, then light is spread
// between each 2x2 columns (light goes 15 blocks at most, so the four around a column's corners are all
// that reach it). A column waits lightWait for its neighbours; one sent without them is sent again when
// they bring it light.

const lightWait = 750 * time.Millisecond

// fillLight gives a column its own light.
func (col *column) fillLight(pos ChunkPos) {
	if !col.lit {
		chunk.LightArea([]*chunk.Chunk{col.c}, int(pos[0]), int(pos[1])).Fill()
		col.lit, col.stale = true, false
	}
}

// unlight makes the column at pos and the corners it is in be lit again.
func (w *World) unlight(pos ChunkPos) {
	w.cols[pos].lit = false
	for x := int32(-1); x <= 0; x++ {
		for z := int32(-1); z <= 0; z++ {
			delete(w.corners, ChunkPos{pos[0] + x, pos[1] + z})
		}
	}
}

// light lights the column at pos with the neighbours that are in, and reports whether all are.
func (w *World) light(pos ChunkPos) bool {
	if w.cols[pos].stale {
		w.unlight(pos)
	}
	all := true
	for x := int32(-1); x <= 0; x++ {
		for z := int32(-1); z <= 0; z++ {
			all = w.lightCorner(ChunkPos{pos[0] + x, pos[1] + z}, pos) && all
		}
	}
	return all
}

// lightCorner spreads light between the four columns from base on, for the one at self.
func (w *World) lightCorner(base, self ChunkPos) bool {
	if w.corners[base] {
		return true
	}
	var cols [4]*column
	var cs [4]*chunk.Chunk
	at := func(i int) ChunkPos { return ChunkPos{base[0] + int32(i&1), base[1] + int32(i>>1)} }
	for i := range cols {
		if cols[i] = w.cols[at(i)]; cols[i] == nil {
			return false
		}
		cs[i] = cols[i].c
	}
	for i, col := range cols {
		col.fillLight(at(i))
	}
	for i, more := range chunk.LightArea(cs[:], int(base[0]), int(base[1])).Spread() {
		if more && cols[i].sent && at(i) != self {
			cols[i].queued = true
		}
	}
	w.corners[base] = true
	return true
}
