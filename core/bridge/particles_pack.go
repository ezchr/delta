package bridge

import (
	"math"

	"github.com/ezchr/delta/bedrockpack/particles"
	"github.com/go-gl/mathgl/mgl64"
	"github.com/sandertv/gophertunnel/minecraft/protocol/packet"
)

// The server packs' own particle effects (particles/*.json), drawn with the closest Java particles
// (bedrockpack/particles): those the server spawns by name and those the animations of custom mobs
// start. The Java client needs nothing from the converted pack for them.

// effectRange is how far away effects are drawn: Java clients show particles up to 32 blocks away.
const effectRange = 32.0

func init() {
	OnTick(func(p *Player) { p.fx.Tick() })
	OnReset(func(p *Player, newConn bool) { p.fx.Clear() })
}

// effects is the player's running particle effects.
func (p *Player) effects() *particles.Emitters {
	p.fx.Set = p.packEffects
	if p.fx.Show == nil {
		p.fx.Show = p.showEffect
	}
	return &p.fx
}

func (p *Player) showEffect(e *particles.Effect, at [3]float64, d particles.Draw, colour uint32) {
	pos := mgl64.Vec3(at).Add(mgl64.Vec3(d.At))
	if pos.Sub(p.mv.pos).Len() > effectRange {
		return
	}
	pt := p.tableParticle(e.Particle, pos, 0)
	pt.scale = e.Size
	if colour != 0 && (e.Tinted || e.Colour == 0) {
		pt.color, pt.color2 = int32(colour|0xff000000), 0
	}
	if particles.NeedsData(pt.name) && pt.state == 0 && pt.item == 0 && e.Colour == 0 && colour == 0 {
		st, ok := p.blockFor(pt.name, pos) // a block particle, of the block that is there
		if !ok {
			return
		}
		pt.state = st
	}
	p.sendParticle(pt, pos, mgl64.Vec3(d.Spread), float32(d.Speed), int32(d.Count))
}

// spawnPackEffect shows an effect of the server's packs; false if they have none of this name.
func (p *Player) spawnPackEffect(pk *packet.SpawnParticleEffect) bool {
	if _, ok := p.packEffects[pk.ParticleName]; !ok {
		return false
	}
	off := vec64(pk.Position)
	last := off
	where := func() ([3]float64, bool) {
		if pk.EntityUniqueID == -1 {
			return off, true
		}
		if e := p.spawnedByUnique(pk.EntityUniqueID); e != nil {
			last = off.Add(e.pos)
		} else if p.rem != nil && pk.EntityUniqueID == p.rem.gd.EntityUniqueID {
			last = off.Add(p.mv.pos)
		}
		return last, true // the entity is gone: where it was
	}
	molang, _ := pk.MoLangVariables.Value()
	return p.effects().Start(pk.ParticleName, nil, nil, false, uint32(molangColour(molang)), where)
}

// animEffects has the animations of a custom mob play their particle effects.
func (p *Player) animEffects(e *entity, me *modelEntity) {
	a := me.anim
	if a == nil || !a.model.Emits() {
		return
	}
	a.st.Emit(p.effects(), me, func(pt [3]float64) ([3]float64, bool) {
		if !e.spawned || e.pos.Sub(p.mv.pos).Len() > effectRange {
			return pt, false
		}
		sin, cos := math.Sincos(float64(e.yaw) * math.Pi / 180)
		k := float64(me.scale * me.script)
		x, y, z := pt[0]*k, pt[1]*k, pt[2]*k
		return [3]float64{e.pos[0] + x*cos - z*sin, e.pos[1] + y, e.pos[2] + x*sin + z*cos}, true
	})
}
