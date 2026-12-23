package bridge

import (
	"testing"

	"github.com/ezchr/go-mcjava/latest"
	"github.com/ezchr/go-mcjava/version"
	"github.com/go-gl/mathgl/mgl64"
)

// TestServerDrivenRideMovesView: in a vehicle the server moves, the Java client sends no position; the
// chunks follow the vehicle.
func TestServerDrivenRideMovesView(t *testing.T) {
	p, take := soundPlayer(t, version.Newest)
	p.viewDistance = 4
	p.world = newWorld(p.rem.pal, 0)
	p.sendCentre(mgl64.Vec3{8, 80, 8}, true)
	e := &entity{rid: 7, uniq: 7, id: 50, spawned: true}
	p.ents.ride = rideState{uniq: 7, rid: 7}
	centres := func(x float64) (n int) {
		take()
		p.moveEntity(e, mgl64.Vec3{x, 80, 8}, 0, 0, 0, false, false)
		for _, o := range take() {
			if o.id == latest.ClientboundPlaySetChunkCacheCenter {
				n++
			}
		}
		return
	}
	if n := centres(24); n != 1 || p.centre != [2]int32{1, 0} || p.mv.pos[0] != 24 {
		t.Fatal("the view did not follow the vehicle:", n, p.centre, p.mv.pos)
	}
	p.ents.ride.driving = true
	if n := centres(200); n != 0 {
		t.Fatal("the client drives this one: it says where it is itself")
	}
	p.ents.ride = rideState{}
	if n := centres(400); n != 0 {
		t.Fatal("somebody else's vehicle moved the view")
	}
}
