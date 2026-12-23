package bridge

import (
	"math"

	"github.com/go-gl/mathgl/mgl64"
)

// The water's surface. The Java client swims as long as its feet are in water. BDS only looks at
// the player's box shrunk by 0.4 below: with the feet less than 0.4 blocks under the top of the
// water block it moves the player as in the air (no swimming up, gravity 0.08, drag 0.91). So every
// time a player bobbed out of the water holding jump, the server's fell back sooner, and 5 to 10
// ticks later it corrected the client by 0.75 blocks.
//
// Two more rules of BDS's differ: a player against a wall whose box would be out of the water 0.6
// higher is thrown up at 0.3 (Java's comes later), and a sprint-swimming player that holds jump
// swims straight up (Java's is still steered by the look).
//
// There the bridge works out the server's speed itself and moves the client by the
// difference every tick (shiftClient), until the two agree again.

// waterState is the server's speed around the water's surface.
type waterState struct {
	known  bool // vel is known: the last tick was an ordinary one
	active bool
	vel    mgl64.Vec3 // the server's speed at the end of the last tick
	synced bool       // the client was given it on leaving the water
	ticks  int
	exit   bool // BDS throws the player up at the wall after the last tick
}

const (
	swimUp     = 0.04
	waterDrag  = 0.8
	sprintDrag = 0.9
	waterPull  = 0.005
	moveAccel  = 0.02 * 0.98
	wallExit   = 0.3
)

// bdsWet reports whether BDS moves a player at pos as in water.
func (p *Player) bdsWet(pos mgl64.Vec3) bool {
	return p.waterIn(pos, 0.2, 0.4, 1.4, 1)
}

// javaWet reports whether the Java client does.
func (p *Player) javaWet(pos mgl64.Vec3) bool {
	return p.waterIn(pos, 0.299, 0.001, 1.799, 8.0/9)
}

// waterIn reports whether a box (r to the sides, from lo to hi above pos) reaches into water whose
// top block is filled up to surface.
func (p *Player) waterIn(pos mgl64.Vec3, r, lo, hi, surface float64) bool {
	for y := int(math.Floor(pos[1] + lo)); y <= int(math.Floor(pos[1]+hi)); y++ {
		for x := int(math.Floor(pos[0] - r)); x <= int(math.Floor(pos[0]+r)); x++ {
			for z := int(math.Floor(pos[2] - r)); z <= int(math.Floor(pos[2]+r)); z++ {
				at := mgl64.Vec3{float64(x) + 0.5, float64(y) + 0.5, float64(z) + 0.5}
				if !p.isWater(at) {
					continue
				}
				top := surface
				if p.isWater(at.Add(mgl64.Vec3{0, 1, 0})) {
					top = 1
				}
				if pos[1]+lo < float64(y)+top {
					return true
				}
			}
		}
	}
	return false
}

// inputAccel is the speed the move keys add in a tick in the air or in water.
func (m *movement) inputAccel() mgl64.Vec3 {
	var f, l float64
	if m.keys&keyForward != 0 {
		f++
	}
	if m.keys&keyBackward != 0 {
		f--
	}
	if m.keys&keyLeft != 0 {
		l++
	}
	if m.keys&keyRight != 0 {
		l--
	}
	if n := math.Hypot(f, l); n > 1 {
		f, l = f/n, l/n
	}
	a := moveAccel
	if m.keys&keyShift != 0 {
		a *= 0.3
	}
	sin, cos := math.Sincos(float64(m.yaw) * math.Pi / 180)
	return mgl64.Vec3{(l*cos - f*sin) * a, 0, (f*cos + l*sin) * a}
}

// slow is the drag and gravity at the end of a tick, in water or in the air.
func (m *movement) slow(v mgl64.Vec3, wet bool) mgl64.Vec3 {
	if !wet {
		return mgl64.Vec3{v[0] * 0.91, (v[1] - 0.08) * 0.98, v[2] * 0.91}
	}
	h, pull := waterDrag, waterPull
	if m.sprinting {
		h, pull = sprintDrag, 0
	}
	return mgl64.Vec3{v[0] * h, v[1]*waterDrag - pull, v[2] * h}
}

// assistWater moves the client to where BDS has it after this tick at the water's surface (see
// above). It runs before the input is made.
func (p *Player) assistWater() {
	m := &p.mv
	w := &m.water
	move := m.at().Sub(m.lastPos)
	if p.self.flying || m.gliding || m.held != nil || m.teleported || p.self.sleeping || p.self.dead ||
		m.onGround || m.climb.active || p.world == nil || p.rem == nil {
		*w = waterState{known: !m.teleported && m.held == nil, vel: m.slow(move, p.javaWet(m.lastPos))}
		return
	}
	srv, java := p.bdsWet(m.lastPos), p.javaWet(m.lastPos)
	jump := m.keys&keyJump != 0
	swimUpwards := srv && java && m.sprinting && jump
	// The client was thrown up at a wall and BDS's player was not (it came from above the water).
	hop := !w.active && w.known && java && !w.exit && move[1] > 0.29 && move[1] < 0.35 && w.vel[1] < 0.2
	if !w.active {
		if !w.known || srv == java && !w.exit && !swimUpwards && !hop {
			*w = waterState{known: true, vel: m.slow(move, java)}
			if srv && p.thrownUp() {
				w.vel[1], w.exit = wallExit, true
			}
			return
		}
		w.active, w.exit = true, false
	}
	w.ticks++
	v := w.vel.Add(m.inputAccel())
	if srv && jump {
		v[1] += swimUp
	} else if srv && m.sprinting {
		if look := float64(lookVec(m.yaw, m.pitch)[1]); look <= 0 || p.isWater(m1(m.lastPos, 0.9)) {
			k := 0.06
			if look < -0.2 {
				k = 0.085
			}
			v[1] += (look - v[1]) * k
		}
	}
	if m.hCollision {
		v[0], v[2] = move[0], move[2] // the walls stop both
	}
	d := v.Sub(move)
	if d.Len() > 0.7 || w.ticks > 60 && !swimUpwards {
		*w = waterState{known: true, vel: m.slow(move, java)}
		return
	}
	want := d[1]
	d[1] = p.clearStep(want)
	d = p.clearSide(d)
	landed := want != d[1]
	if landed {
		v[1] = 0
	}
	w.vel = m.slow(v, srv)
	if w.exit = srv && p.thrownUp(); w.exit {
		w.vel[1] = wallExit
	}
	if srv == java && !w.exit && !swimUpwards && !landed && d.Len() < climbEps {
		*w = waterState{known: true, vel: w.vel}
		if d.Len() < 1e-6 {
			return
		}
	}
	if landed || hop {
		p.shiftClient(d, mgl64.Vec3{0, w.vel[1], 0}, relDX|relDZ)
		return
	}
	if java || srv || w.synced {
		p.shiftClient(d, mgl64.Vec3{}, relDX|relDY|relDZ)
		return
	}
	// Out of the water on both: only drag and gravity from here on, so the client gets the
	// server's speed for the tick it applies this in.
	w.synced = true
	vel := w.vel
	for i := 1; i < int(math.Round(max(1, min(m.tpLag, 10)))); i++ {
		vel = m.slow(vel.Add(m.inputAccel()), false)
	}
	p.shiftClient(d, vel, 0)
}

// thrownUp reports whether BDS throws a player in water up after this tick: it is at a wall, and its
// box 0.6 higher is clear of blocks and water.
func (p *Player) thrownUp() bool {
	m := &p.mv
	if !m.hCollision {
		// It may still be a hair away from the wall that stopped the server's player.
		a := m.inputAccel()
		if a = a.Mul(0.003 / moveAccel); p.clearSide(a) == a {
			return false
		}
	}
	for _, dy := range []float64{0.6, 1.5, 2.4} {
		at := m1(m.at(), dy)
		if p.isWater(at) || p.solidUnder(at, at[1]) {
			return false
		}
	}
	return true
}
