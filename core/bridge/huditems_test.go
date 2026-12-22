package bridge

import "testing"

func TestHudItemFrames(t *testing.T) {
	for _, c := range []struct {
		t    int64
		want int
	}{{6000, 0}, {18000, 32}, {30000, 0}} {
		if got := clockFrame(c.t); got != c.want {
			t.Errorf("clock at %d: %d, want %d", c.t, got, c.want)
		}
	}
	// Yaw 0 looks to +z, 90 to -x.
	for _, c := range []struct {
		dx, dz, yaw float64
		want        int
	}{{0, 10, 0, 16}, {-10, 0, 90, 16}, {0, -10, 0, 0}, {0, 10, 360, 16}, {-10, 0, 0, 24}, {10, 0, 0, 8}} {
		if got := compassFrame(c.dx, c.dz, c.yaw); got != c.want {
			t.Errorf("compass to %v,%v yaw %v: %d, want %d", c.dx, c.dz, c.yaw, got, c.want)
		}
	}
	p, _ := hudPlayer()
	p.javaDim = overworldDim
	p.clock.time = 6000
	p.sendSpawnPoint(0, 64, 100)
	if !p.hudItemFrames() || p.hudItemFrames() && p.hudOv.death.ok {
		t.Error("frames not set")
	}
	if g := p.hudOv.globals; g["item:clock"] != "0" || g["item:compass"] != "16" {
		t.Errorf("globals %v", g)
	}
}
