package bridge

import (
	"math"
	"strings"

	"github.com/go-gl/mathgl/mgl64"
)

// Climbing. Both games set the vertical speed to 0.2 when a player climbs (against the wall, or
// with the jump key), but Bedrock does it after the tick's gravity and Java before: a Bedrock
// player climbs 0.2 blocks a tick, a Java one (0.2-0.08)*0.98 = 0.1176. Down a ladder Bedrock
// falls at up to 0.2 a tick, Java 0.15; up scaffolding Bedrock goes 0.15. So the server ran ahead
// of the client by 0.08 blocks a tick and corrected it 0.72 blocks every half second.
//
// The bridge knows both rules, so it makes up the difference tick by tick: the input reports where
// the server has the player, and the client is moved by the same small step (a relative teleport
// that keeps its speed), which looks like climbing at Bedrock's speed.

const (
	javaClimb       = (0.2 - 0.08) * 0.98
	javaClimbDown   = -0.15
	climbEps        = 1e-3
	climbLeaveTicks = 12 // how long after leaving the ladder the speeds may take to agree
)

// climbState is the climb the bridge follows.
type climbState struct {
	active bool
	vel    float64 // the server's vertical movement in the last input
	synced bool    // the client was given the server's speed after the climb
	off    int     // inputs since the player left the climbable block
	step   float64 // the client's walking step before the ladder slowed it
	slowed bool    // the last step was slowed to Java's 0.15
}

// climbSpeed is Bedrock's speed up and down in the block at a feet position; 0: not climbable.
func (p *Player) climbSpeed(pos mgl64.Vec3) (up, down float64) {
	if p.world == nil || p.rem == nil {
		return 0, 0
	}
	i, ok := p.world.Block(blockPosOf(pos))
	if !ok {
		return 0, 0
	}
	switch n := strings.TrimPrefix(p.rem.pal.Name(i), "minecraft:"); {
	case n == "scaffolding":
		return 0.15, -0.15
	case n == "ladder", n == "vine", strings.HasPrefix(n, "cave_vines"),
		strings.HasPrefix(n, "twisting_vines"), strings.HasPrefix(n, "weeping_vines"):
		return 0.2, -0.2
	}
	return 0, 0
}

// assistClimb moves the client to where BDS has it after this tick of climbing (see above). It runs
// before the input is made.
func (p *Player) assistClimb() {
	m := &p.mv
	c := &m.climb
	dy := m.at()[1] - m.lastPos[1]
	prev := m.lastDY
	m.lastDY = dy
	early := p.climbsEarly()
	if early {
		m.onGround = false
	}
	if p.self.flying || m.gliding || m.held != nil || m.teleported || p.self.sleeping || p.self.dead || m.onGround ||
		p.waterGravityAt(m.lastPos) != waterOut {
		*c = climbState{step: c.step, slowed: c.slowed}
		return
	}
	up, down := p.climbSpeed(m.lastPos)
	climbing := up > 0 && math.Abs(dy-javaClimb) < climbEps || early
	switch {
	case climbing:
		c.active, c.synced, c.off = true, false, 0
		c.vel = up
	case c.active:
		c.vel = (c.vel - 0.08) * 0.98
	case up > 0 && math.Abs(dy-javaClimbDown) < climbEps:
		c.active, c.synced, c.off = true, true, 0
		c.vel = (prev - 0.08) * 0.98
	default:
		return
	}
	if up > 0 {
		c.vel = max(c.vel, down)
		c.off = 0
	} else {
		c.off++
	}
	d := c.vel - dy
	if math.Abs(d) > 0.3 || c.off > climbLeaveTicks || (c.off > 0 && math.Abs(d) < climbEps) {
		*c = climbState{} // the speeds agree again, or something else moves the player
		return
	}
	m.lastDY = c.vel
	d = p.clearStep(d)
	if math.Abs(d) < 1e-6 {
		return
	}
	off, vel, rel := mgl64.Vec3{0, d, 0}, mgl64.Vec3{}, int32(relDX|relDY|relDZ)
	if !climbing && !c.synced {
		// Let go, or over the top: from here on both only fall, so the client gets the server's
		// speed for the tick it applies this in.
		c.synced = true
		rel = relDX | relDZ
		vel[1] = c.vel
		for i := 0; i < int(math.Round(max(1, min(m.tpLag, 10)))); i++ {
			vel[1] = (vel[1] - 0.08) * 0.98
		}
	}
	p.shiftClient(off, vel, rel)
}

// climbsEarly reports whether BDS already climbs in the tick in which the client reaches the wall
// behind a ladder: Java slows a player walking in a ladder's block to 0.15 blocks a tick, BDS does
// not, so when the last bit was short enough its player was at the wall a tick before.
func (p *Player) climbsEarly() bool {
	m := &p.mv
	c := &m.climb
	move := m.at().Sub(m.lastPos)
	step := max(math.Abs(move[0]), math.Abs(move[2]))
	slowed := c.slowed
	c.slowed = math.Abs(step-0.15) < climbEps
	if !c.slowed && step > 0.15 {
		c.step = step
	}
	if !slowed || !m.hCollision || !m.onGround || step+0.15 > c.step {
		return false
	}
	up, _ := p.climbSpeed(m.lastPos)
	return up == 0.2 && m.keys&(keyForward|keyBackward|keyLeft|keyRight) != 0
}
