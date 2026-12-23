package bridge

import (
	"testing"

	"github.com/ezchr/go-mcjava/latest"
	"github.com/ezchr/go-mcjava/version"
	"github.com/sandertv/gophertunnel/minecraft/protocol"
	"github.com/sandertv/gophertunnel/minecraft/protocol/packet"
)

// TestCushion: one entity on versions that have cushions, a clickable box and a carpet on 26.2, all removed again.
func TestCushion(t *testing.T) {
	for _, v := range version.All {
		p, take := soundPlayer(t, v)
		p.addActor(&packet.AddActor{EntityRuntimeID: 9, EntityUniqueID: 9, EntityType: "minecraft:cushion",
			EntityMetadata: protocol.EntityMetadata{protocol.EntityDataKeyVariant: int32(14)}})
		e := p.ents.shown[9]
		if e == nil {
			t.Fatal(v.Name, "not shown")
		}
		want := 1
		if v.BuiltinID("minecraft:entity_type", "minecraft:cushion") < 0 {
			want = 2
		}
		if n := count(take(), latest.ClientboundPlayAddEntity); n != want || cushionColour(e) != 1 {
			t.Fatal(v.Name, "entities:", n, "colour:", cushionColour(e))
		}
		p.removeEntity(9, false)
		if n := count(take(), latest.ClientboundPlayRemoveEntities); n != want {
			t.Fatal(v.Name, "removed:", n)
		}
	}
}
