package bridge

import (
	"bytes"
	"testing"

	"github.com/ezchr/go-mcjava/latest"
	"github.com/ezchr/go-mcjava/version"
	"github.com/ezchr/go-mcjava/wire"
	"github.com/go-gl/mathgl/mgl64"
)

// TestPositionSyncLayouts: entity_position_sync in the layout of each client version: 26.2 a
// velocity in place of the path, 26.3 a linear path, 26.4 the head yaw after the pitch (a 26.4
// client failed to decode the 26.3 form).
func TestPositionSyncLayouts(t *testing.T) {
	for _, v := range []*version.Version{version.Newest, version.V777, version.V776} {
		p, take := soundPlayer(t, v)
		p.sendPositionSync(7, mgl64.Vec3{1, 2, 3}, 90, 10, 45, true)
		out := take()
		if len(out) != 1 || out[0].id != latest.ClientboundPlayEntityPositionSync {
			t.Fatalf("%s: %d packets", v.Name, len(out))
		}
		var w wire.Writer
		w.VarInt(7)
		if v.Protocol >= 777 {
			w.VarInt(0)
		}
		w.Float64(1)
		w.Float64(2)
		w.Float64(3)
		if v.Protocol < 777 {
			w.Float64(0)
			w.Float64(0)
			w.Float64(0)
		}
		w.Float32(90)
		w.Float32(10)
		if v.Protocol >= 778 {
			w.Float32(45)
		}
		w.Bool(true)
		if !bytes.Equal(out[0].w.B, w.B) {
			t.Errorf("%s:\n got  % x\n want % x", v.Name, out[0].w.B, w.B)
		}
	}
}
