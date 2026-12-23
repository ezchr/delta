package bridge

import (
	"image/color"
	"slices"
	"strings"

	"github.com/go-gl/mathgl/mgl32"
	"github.com/sandertv/gophertunnel/minecraft/protocol"
	"github.com/sandertv/gophertunnel/minecraft/protocol/packet"
)

// A server can have the client draw a text in the world without an entity (PrimitiveShapes, what
// the script API's debug text sends). Java has a text display for it. The other shapes (lines,
// boxes ...) have no Java counterpart and are not shown.

const (
	shapeRID    = uint64(1) << 62 // the shapes' own runtime ids, apart from the server's actors
	shapeTagTop = 0.5             // a name tag stands this far over its actor: a shape's place is the text's
)

func init() {
	OnBedrock(packet.IDPrimitiveShapes, func(p *Player, pk *packet.PrimitiveShapes) {
		for i := range pk.Shapes {
			p.primitiveShape(&pk.Shapes[i])
		}
	})
}

func (p *Player) primitiveShape(s *protocol.PrimitiveShape) {
	rid := shapeRID | s.NetworkID
	text, isText := s.ExtraShapeData.(*protocol.TextShape)
	pos, placed := s.Location.Value()
	// One on an entity (Geyser's text displays): its place is counted from the entity's.
	on, attached := s.AttachedToEntityID.Value()
	var holder *entity
	if attached && on != 0 && on != -1 {
		if holder = p.entityByUnique(on); holder == nil {
			placed = false
		}
	}
	// One that goes away by itself is not shown: nothing here would take it off again.
	left, timed := s.TotalTimeLeft.Value()
	if _, ok := s.Type.Value(); !ok || !isText || !placed || text.Text == "" || timed && left > 0 {
		if p.ents.shown[rid] != nil {
			p.removeEntity(rid, false)
		}
		return
	}
	pos[1] -= shapeTagTop
	off := vec64(pos)
	if holder != nil {
		at := off.Add(holder.pos)
		pos = mgl32.Vec3{float32(at[0]), float32(at[1]), float32(at[2])}
	}
	name := text.Text
	if c, ok := s.Colour.Value(); ok {
		name = nearestCode(c) + strings.ReplaceAll(name, "\n", "\n"+nearestCode(c))
	}
	if e := p.ents.shown[rid]; e != nil && e.pos == vec64(pos) && e.meta[protocol.EntityDataKeyName] == name {
		return // sent again as it is
	}
	p.addTextActor(&packet.AddActor{EntityUniqueID: int64(rid), EntityRuntimeID: rid, EntityType: "delta:text_shape", Position: pos,
		EntityMetadata: protocol.EntityMetadata{
			protocol.EntityDataKeyFlags:             int64(1)<<protocol.EntityDataFlagShowName | int64(1)<<protocol.EntityDataFlagAlwaysShowName,
			protocol.EntityDataKeyName:              name,
			protocol.EntityDataKeyAlwaysShowNameTag: byte(1),
		}})
	if t := p.ents.shown[rid]; t != nil && holder != nil {
		t.shapeOff = off
		holder.shapes = append(removeShape(holder.shapes, rid), rid)
	}
}

func removeShape(s []uint64, rid uint64) []uint64 {
	return slices.DeleteFunc(s, func(r uint64) bool { return r == rid })
}

// moveShapes keeps the texts on e at their place over it.
func (p *Player) moveShapes(e *entity) {
	for _, rid := range e.shapes {
		if t := p.ents.shown[rid]; t != nil {
			p.moveEntity(t, e.pos.Add(t.shapeOff), 0, 0, 0, false, false)
		}
	}
}

// dropShapes takes the texts on e off with it.
func (p *Player) dropShapes(e *entity) {
	shapes := e.shapes
	e.shapes = nil
	for _, rid := range shapes {
		p.removeEntity(rid, false)
	}
}

// textCodes are the colours of the codes 0 to f.
var textCodes = [16][3]int{{0, 0, 0}, {0, 0, 170}, {0, 170, 0}, {0, 170, 170}, {170, 0, 0}, {170, 0, 170}, {255, 170, 0}, {170, 170, 170},
	{85, 85, 85}, {85, 85, 255}, {85, 255, 85}, {85, 255, 255}, {255, 85, 85}, {255, 85, 255}, {255, 255, 85}, {255, 255, 255}}

// nearestCode is the colour code closest to c: a shape's colour is the one its text starts in.
func nearestCode(c color.RGBA) string {
	best, at := 1<<30, 15
	for i, t := range textCodes {
		r, g, b := int(c.R)-t[0], int(c.G)-t[1], int(c.B)-t[2]
		if d := r*r + g*g + b*b; d < best {
			best, at = d, i
		}
	}
	return "\u00a7" + "0123456789abcdef"[at:at+1]
}
