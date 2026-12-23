package bridge

import (
	"math"

	"github.com/go-gl/mathgl/mgl64"
)

// Soul sand and honey slow a Java player down to 0.4 of its speed in every tick it ends less than
// half a block above them, in the air too: jumping across, the client stops short in each jump and
// landing. BDS slows only players who walk on them. So in the air the bridge keeps the server's
// speed and gives the client the difference (shiftClient).

// The same difference on the ground in a ladder's block, where Java allows 0.15 blocks a tick.
//
// And in water less than 0.4 deep, where BDS walks as on dry ground (movement_water.go).
//
// And a player that lands right in front of a block it did not get onto: BDS steps up from where it
// was before the tick (still in the air), Java from the ground it landed on, so BDS has it on top.

// slowState is the server's speed over such a block.
type slowState struct {
	active bool
	last   mgl64.Vec3 // the server's last movement
	ground bool       // it ended on the ground
	landed bool       // it ended on the ground and started in the air
	took   bool       // it started on the ground and ended in the air: a jump
	ticks  int
}

const (
	groundDrag    = 0.91 * 0.6
	airDrag       = 0.91
	groundAccel   = 5     // times moveAccel
	soulSandAccel = 0.544 // BDS's acceleration on soul sand, of the usual
	bdsStep       = 0.5625
)

func (p *Player) assistSlowBlocks() {
	m := &p.mv
	c := &m.slowBlk
	move := m.at().Sub(m.lastPos)
	last := *c
	*c = slowState{last: move, ground: m.onGround, landed: m.onGround && !last.ground, took: last.ground && !m.onGround}
	if p.self.flying || m.gliding || m.held != nil || m.teleported || p.self.sleeping || p.self.dead ||
		m.climb.active || m.water.active || p.world == nil || p.rem == nil || last.last == (mgl64.Vec3{}) {
		return
	}
	wading := p.javaWet(m.lastPos)
	if wading && (!m.onGround || !last.ground || m.hCollision || p.bdsWet(m.lastPos) || m.keys&(keyForward|keyBackward|keyLeft|keyRight) == 0) {
		return
	}
	a := m.inputAccel()
	if m.sprinting {
		a = a.Mul(1.3)
	}
	if m.hCollision {
		if c.landed && move[1] < 0 {
			p.stepUpLanding(last.last.Mul(airDrag).Add(a), move)
		}
		return
	}
	under := p.blockName(m1(m.lastPos, -0.5))
	sand := under == "soul_sand"
	slowed := false
	f := airDrag // the drag of the last tick, by the ground it started on
	switch {
	case !last.ground && !m.onGround, c.landed && sand:
		slowed = sand || under == "honey_block"
		if last.took {
			f = groundDrag
		}
	case c.took && sand && last.landed:
		// Down and up again: BDS never walked on the soul sand.
		slowed = true
		a = a.Mul(groundAccel * soulSandAccel)
		if m.sprinting {
			sin, cos := math.Sincos(float64(m.yaw) * math.Pi / 180)
			a = a.Add(mgl64.Vec3{-sin * 0.2, 0, cos * 0.2})
		}
	case last.ground && m.onGround && (last.active || wading || p.walksOffLadder(move)):
		slowed = wading || p.walksOffLadder(move)
		f = groundDrag
		a = a.Mul(groundAccel)
	default:
		return
	}
	if !slowed && !last.active {
		return
	}
	v := mgl64.Vec3{last.last[0]*f + a[0], move[1], last.last[2]*f + a[2]}
	d := v.Sub(move)
	d[1] = 0
	if d.Len() > 0.4 || last.ticks > 40 || d.Len() < climbEps {
		return
	}
	c.active, c.last, c.ticks = true, v, last.ticks+1
	if slowed {
		p.shiftClient(d, mgl64.Vec3{}, relDX|relDY|relDZ)
		return
	}
	vel := mgl64.Vec3{v[0] * f, 0, v[2] * f}
	for i := 1; i < int(math.Round(max(1, min(m.tpLag, 10)))); i++ {
		vel = mgl64.Vec3{(vel[0] + a[0]) * f, 0, (vel[2] + a[2]) * f}
	}
	p.shiftClient(d, vel, relDY)
}

// walksOffLadder reports whether Java slowed this step on the ground to its climbing speed, with no
// wall ahead (movement_climb.go has the way up).
func (p *Player) walksOffLadder(move mgl64.Vec3) bool {
	if up, _ := p.climbSpeed(p.mv.lastPos); up == 0 {
		return false
	}
	slowed := false
	for _, i := range []int{0, 2} {
		if math.Abs(math.Abs(move[i])-0.15) < climbEps {
			var ahead mgl64.Vec3
			ahead[i] = math.Copysign(0.9, move[i])
			if p.blocked(ahead) {
				return false
			}
			slowed = true
		}
	}
	return slowed
}

// stepUpLanding moves a player that landed against a block onto it, where BDS steps up. v is the
// movement it would have made without the block.
func (p *Player) stepUpLanding(v, move mgl64.Vec3) {
	m := &p.mv
	d := v.Sub(move)
	d[1] = 0
	if l := d.Len(); l < 0.01 || l > 0.7 {
		return
	}
	target := m.at().Add(d)
	from := math.Ceil(target[1]*16+0.01) / 16
	for y := from; y <= m.lastPos[1]+bdsStep; y += 1.0 / 16 {
		target[1] = y
		if p.fits(target) {
			if y <= from || y-m.at()[1] <= 0.6 {
				return // Java's own step
			}
			d[1] = y - m.at()[1]
			m.slowBlk.last = v
			p.moveClient(d, mgl64.Vec3{v[0] * groundDrag, 0, v[2] * groundDrag}, relDY)
			m.hCollision = false
			return
		}
	}
}

// fits reports whether a standing player has room at a feet position.
func (p *Player) fits(pos mgl64.Vec3) bool {
	for _, dx := range []float64{-playerHalf, playerHalf} {
		for _, dz := range []float64{-playerHalf, playerHalf} {
			for _, dy := range []float64{0.01, 0.5, 0.9, 1.4, 1.79} {
				if p.solidAt(pos.Add(mgl64.Vec3{dx, dy, dz})) {
					return false
				}
			}
		}
	}
	return true
}
