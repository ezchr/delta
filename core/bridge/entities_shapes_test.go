package bridge

import (
	"image/color"
	"testing"

	"github.com/ezchr/go-mcjava/version"
	"github.com/go-gl/mathgl/mgl32"
	"github.com/go-gl/mathgl/mgl64"
	"github.com/sandertv/gophertunnel/minecraft/protocol"
	"github.com/sandertv/gophertunnel/minecraft/protocol/packet"
)

// TestTextShape: a text shape is a text display; sent again it stays, changed it is replaced, and
// an entry without a type takes it away.
func TestTextShape(t *testing.T) {
	p, take := soundPlayer(t, version.Newest)
	send := func(text string, typ protocol.Optional[uint8]) int {
		take()
		p.dispatchBedrock(&packet.PrimitiveShapes{Shapes: []protocol.PrimitiveShape{{NetworkID: 7, Type: typ,
			Location: protocol.Option(mgl32.Vec3{1, 2, 3}), ExtraShapeData: &protocol.TextShape{Text: text}}}})
		return len(take())
	}
	is := protocol.Option(uint8(protocol.PrimitiveShapeText))
	if send("Lobby", is) == 0 || p.ents.shown[shapeRID|7] == nil || p.ents.shown[shapeRID|7].java != "minecraft:text_display" {
		t.Fatal("not shown")
	}
	if n := send("Lobby", is); n != 0 {
		t.Fatalf("sent again: %d packets", n)
	}
	if send("Shop", is) == 0 || p.ents.shown[shapeRID|7].meta[protocol.EntityDataKeyName] != "Shop" {
		t.Fatal("not changed")
	}
	if send("", protocol.Optional[uint8]{}) == 0 || p.ents.shown[shapeRID|7] != nil {
		t.Fatal("not removed")
	}
}

// TestAttachedTextShape: a text on an entity stands over it, moves and goes with it.
func TestAttachedTextShape(t *testing.T) {
	p, _ := soundPlayer(t, version.Newest)
	p.dispatchBedrock(&packet.AddActor{EntityType: "minecraft:armor_stand", EntityRuntimeID: 5, EntityUniqueID: 55, Position: mgl32.Vec3{10, 60, 20},
		EntityMetadata: protocol.EntityMetadata{protocol.EntityDataKeyScale: float32(0)}})
	p.dispatchBedrock(&packet.PrimitiveShapes{Shapes: []protocol.PrimitiveShape{{NetworkID: 5, Type: protocol.Option(uint8(protocol.PrimitiveShapeText)),
		AttachedToEntityID: protocol.Option(int64(55)), Colour: protocol.Option(color.RGBA{85, 255, 85, 255}),
		Location: protocol.Option(mgl32.Vec3{0, 0.25, 0}), ExtraShapeData: &protocol.TextShape{Text: "Shop"}}}})
	e := p.ents.shown[shapeRID|5]
	if e == nil || e.pos != (mgl64.Vec3{10, 59.75, 20}) || e.meta[protocol.EntityDataKeyName] != "§aShop" {
		t.Fatalf("text: %+v", e)
	}
	p.moveEntity(p.ents.shown[5], mgl64.Vec3{12, 61, 20}, 0, 0, 0, false, false)
	if e.pos != (mgl64.Vec3{12, 60.75, 20}) {
		t.Fatalf("not moved along: %v", e.pos)
	}
	p.dispatchBedrock(&packet.RemoveActor{EntityUniqueID: 55})
	if p.ents.shown[shapeRID|5] != nil {
		t.Fatal("still there without its entity")
	}
}
