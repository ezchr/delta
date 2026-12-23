package bridge

import (
	"delta/core/internal/blocks"

	"github.com/ezchr/go-mcjava/latest"
	"github.com/sandertv/gophertunnel/minecraft/protocol"
)

// Java clients before 26.3 have no cushions: they get an interaction entity of its size, which they click and
// sit on, with a block display of a carpet of its colour riding it.

const cushionHeight = 0.25

var dyeNames = [16]string{"white", "orange", "magenta", "light_blue", "yellow", "lime", "pink", "gray",
	"light_gray", "cyan", "purple", "blue", "brown", "green", "red", "black"}

// cushionColour is a cushion's Java dye id: Bedrock's variant counts from black, Java from white.
func cushionColour(e *entity) int32 {
	return 15 - metaInt(e.meta, protocol.EntityDataKeyVariant)&15
}

// showCushionCarpet spawns the carpet of a cushion shown as an interaction entity.
func (p *Player) showCushionCarpet(e *entity) {
	if e.bedrock != "minecraft:cushion" || e.java == "minecraft:cushion" || p.rem == nil {
		return
	}
	typ := p.ver().BuiltinID("minecraft:entity_type", "minecraft:block_display")
	name := "minecraft:" + dyeNames[cushionColour(e)] + "_carpet"
	props, _ := blocks.Registry{P: p.rem.pal}.DefaultProperties(name)
	i, ok := p.rem.pal.Lookup(name, props)
	if typ < 0 || !ok {
		return
	}
	p.dropCushionCarpet(e)
	id := p.ents.next
	p.ents.next++
	w := p.pk()
	w.VarInt(id)
	w.UUID(entityUUID(uint64(id) | 1<<61))
	w.VarInt(typ)
	w.Float64(e.pos[0])
	w.Float64(e.pos[1])
	w.Float64(e.pos[2])
	w.LpVec3(0, 0, 0)
	w.Angle(0)
	w.Angle(0)
	w.Angle(0)
	w.VarInt(0)
	p.send(latest.ClientboundPlayAddEntity, w)
	w = p.pk()
	w.VarInt(id)
	if p.dataHead(w, edDisplayTranslation) { // drawn from its corner; a rider sits on top of the entity
		w.Float32(-0.5)
		w.Float32(-cushionHeight)
		w.Float32(-0.5)
	}
	if p.dataHead(w, edBlockDisplayState) {
		w.VarInt(p.ver().BlockState(int32(p.rem.pal.Java(i, false))))
	}
	w.Byte(0xff)
	p.send(latest.ClientboundPlaySetEntityData, w)
	e.parts = []int32{id} // showEntity sends the riders
}

// dropCushionCarpet removes it.
func (p *Player) dropCushionCarpet(e *entity) {
	if e.bedrock != "minecraft:cushion" || len(e.parts) == 0 {
		return
	}
	w := p.pk()
	w.VarInt(int32(len(e.parts)))
	for _, id := range e.parts {
		w.VarInt(id)
	}
	p.send(latest.ClientboundPlayRemoveEntities, w)
	e.parts = nil
}
