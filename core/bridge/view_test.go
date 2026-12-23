package bridge

import (
	"testing"

	"github.com/df-mc/dragonfly/server/block/cube"
	"github.com/df-mc/dragonfly/server/world/chunk"
	"github.com/ezchr/go-mcjava/latest"
	"github.com/ezchr/go-mcjava/version"
	"github.com/go-gl/mathgl/mgl64"
)

// TestViewMoves: a server that sees further than the Java client sends columns the client would drop:
// they wait until the player is near, and one left behind is sent again when they come back.
func TestViewMoves(t *testing.T) {
	p, take := soundPlayer(t, version.Newest)
	p.viewDistance, p.chunkRate, p.javaDim = 4, 64, DimOverworld
	p.world = newWorld(p.rem.pal, 0)
	for x := int32(-10); x <= 10; x++ {
		p.world.cols[ChunkPos{x, 0}] = &column{c: chunk.New(p.world.reg, p.world.r), be: map[cube.Pos]map[string]any{}, queued: true}
	}
	at := func(chunkX int) (sent, forgot int) {
		take()
		p.batchInFlight = false
		p.sendCentre(mgl64.Vec3{float64(chunkX)*16 + 8, 80, 8}, false)
		p.sendChunkBatch()
		for _, o := range take() {
			switch o.id {
			case latest.ClientboundPlayLevelChunkWithLight:
				sent++
			case latest.ClientboundPlayForgetLevelChunk:
				forgot++
			}
		}
		return
	}
	if s, f := at(0); s != 11 || f != 0 {
		t.Fatal("first:", s, f)
	}
	if s, f := at(5); s != 5 || f != 4 {
		t.Fatal("moved:", s, f)
	}
	if s, f := at(0); s != 4 || f != 4 {
		t.Fatal("back:", s, f)
	}
}
