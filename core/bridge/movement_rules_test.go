package bridge

import (
	"math"
	"testing"

	"github.com/df-mc/dragonfly/server/world/chunk"
	"github.com/go-gl/mathgl/mgl64"
	"github.com/sandertv/gophertunnel/minecraft/protocol/packet"
)

// blockPlayer is a movePlayer in a loaded chunk with these blocks (names without a namespace).
func blockPlayer(t *testing.T, blocks map[[3]int]string) (*Player, func() []*packet.PlayerAuthInput) {
	t.Helper()
	p, take := movePlayer(t)
	col := &column{c: chunk.New(p.world.reg, p.world.r)}
	p.world.cols[ChunkPos{0, 0}] = col
	for at, name := range blocks {
		var state map[string]any
		switch name {
		case "ladder":
			state = map[string]any{"facing_direction": int32(2)}
		case "chest":
			state = map[string]any{"minecraft:cardinal_direction": "north"}
		}
		i, ok := p.rem.pal.Lookup("minecraft:"+name, state)
		if !ok {
			t.Fatalf("no block %s", name)
		}
		col.c.SetBlock(uint8(at[0]), int16(at[1]), uint8(at[2]), 0, i)
	}
	return p, take
}

func floor(name string, y int) map[[3]int]string {
	m := map[[3]int]string{}
	for x := 0; x < 16; x++ {
		for z := 0; z < 16; z++ {
			m[[3]int{x, y, z}] = name
		}
	}
	return m
}

func reported(in *packet.PlayerAuthInput) mgl64.Vec3 {
	return vec64(in.Position).Sub(mgl64.Vec3{0, eyeHeight, 0})
}

// The jump key held while the client walks off an edge, or stands, is no jump for BDS.
func TestHeldJumpOnlyWhenGoingUp(t *testing.T) {
	p, take := movePlayer(t)
	tick(t, p, keyForward, mgl64.Vec3{0.5, 64, 0.5}, 0, 0, true)
	take()
	tick(t, p, keyForward|keyJump, mgl64.Vec3{0.5, 63.92, 0.8}, 0, 0, false)
	if in := take()[0]; in.InputData.Load(packet.InputFlagJumping) || in.InputData.Load(packet.InputFlagStartJumping) {
		t.Error("walking off an edge with the key held: a jump")
	}
	p, take = movePlayer(t)
	tick(t, p, keyForward, mgl64.Vec3{0.5, 64, 0.5}, 0, 0, true)
	take()
	tick(t, p, keyForward|keyJump, mgl64.Vec3{0.5, 64.42, 0.8}, 0, 0, false)
	if in := take()[0]; !in.InputData.Load(packet.InputFlagJumping) || !in.InputData.Load(packet.InputFlagStartJumping) {
		t.Error("a jump without Jumping and StartJumping")
	}
}

// The sneak key of a jump's own tick reaches BDS a tick later: it would stop the player.
func TestSneakInJumpTick(t *testing.T) {
	p, take := movePlayer(t)
	tick(t, p, keyForward, mgl64.Vec3{0.5, 64, 0.5}, 0, 0, true)
	tick(t, p, keyForward|keyJump|keyShift, mgl64.Vec3{0.5, 64.42, 0.8}, 0, 0, false)
	tick(t, p, keyForward|keyJump|keyShift, mgl64.Vec3{0.5, 64.7532, 1}, 0, 0, false)
	in := take()
	if in[1].InputData.Load(packet.InputFlagSneaking) || in[1].MoveVector[1] != 1 {
		t.Errorf("the jump's tick sneaks (move %v)", in[1].MoveVector)
	}
	if !in[2].InputData.Load(packet.InputFlagSneaking) || !in[2].InputData.Load(packet.InputFlagStartSneaking) {
		t.Error("the tick after it does not")
	}
}

// Climbing a ladder is told to BDS at Bedrock's 0.2 blocks a tick.
func TestClimbSpeed(t *testing.T) {
	b := floor("stone", 63)
	for y := 64; y < 72; y++ {
		b[[3]int{5, y, 5}] = "ladder"
	}
	p, take := blockPlayer(t, b)
	p.mv.reset(mgl64.Vec3{5.5, 65, 5.5}, 0, 0)
	pos := mgl64.Vec3{5.5, 65, 5.5}
	tick(t, p, keyJump, pos, 0, 0, false)
	take()
	last := p.mv.lastPos[1]
	for i := 0; i < 5; i++ {
		pos[1] += javaClimb
		tick(t, p, keyJump, pos, 0, 0, false)
		y := reported(take()[0])[1]
		if math.Abs(y-last-0.2) > 1e-3 {
			t.Errorf("tick %d: climbed %.4f, want 0.2", i, y-last)
		}
		last = y
	}
}

// A chest is 0.95 high on BDS and 0.875 on Java.
func TestStandingOnAChest(t *testing.T) {
	p, take := blockPlayer(t, map[[3]int]string{{5, 64, 5}: "chest"})
	at := mgl64.Vec3{5.5, 64.875, 5.5}
	p.mv.reset(at, 0, 0)
	tick(t, p, 0, at, 0, 0, true)
	if y := reported(take()[0])[1]; math.Abs(y-64.95) > 1e-3 {
		t.Errorf("standing at %.4f, want 64.95", y)
	}
	if p.mv.pos != at {
		t.Errorf("the client was moved to %v", p.mv.pos)
	}
}

// Sneaking at an edge: BDS holds the player 0.025 further in than Java does.
func TestSneakingAtAnEdge(t *testing.T) {
	p, take := blockPlayer(t, map[[3]int]string{{5, 63, 5}: "stone"})
	at := mgl64.Vec3{5.5, 64, 5.5}
	p.mv.reset(at, 0, 0)
	tick(t, p, keyShift, at, 0, 0, true)
	tick(t, p, keyShift, mgl64.Vec3{5.5, 64, 6.29}, 0, 0, true)
	in := take()
	if z := reported(in[1])[2]; z > 6.275 || z < 6.25 || !in[1].InputData.Load(packet.InputFlagSneaking) {
		t.Errorf("told z %.4f (sneaking %v), want just inside 6.275", z, in[1].InputData.Load(packet.InputFlagSneaking))
	}
	// Further out than BDS allows when the key goes down: no sneaking until there is ground.
	p.mv.reset(mgl64.Vec3{5.5, 64, 6.29}, 0, 0)
	p.mv.shiftKey, p.mv.wasSneaking = false, false
	tick(t, p, 0, mgl64.Vec3{5.5, 64, 6.29}, 0, 0, true)
	tick(t, p, keyShift, mgl64.Vec3{5.5, 64, 6.29}, 0, 0, true)
	tick(t, p, keyShift, mgl64.Vec3{5.5, 64, 6.2}, 0, 0, true)
	in = take()
	if in[1].InputData.Load(packet.InputFlagSneaking) || !in[2].InputData.Load(packet.InputFlagSneaking) {
		t.Error("sneaking told while BDS would hold the player, or not after")
	}
}

// A step of the server's is not given to a client that would end up in a block.
func TestNoShiftIntoABlock(t *testing.T) {
	p, _ := blockPlayer(t, floor("stone", 63))
	at := mgl64.Vec3{5.5, 64.02, 5.5}
	p.mv.reset(at, 0, 0)
	p.shiftClient(mgl64.Vec3{0, -0.3, 0}, mgl64.Vec3{}, relDX|relDY|relDZ)
	p.settleLift()
	if p.mv.pos[1] < 64 || p.mv.at()[1] < 64 {
		t.Errorf("client at %v, told %v: in the floor", p.mv.pos, p.mv.at())
	}
}
