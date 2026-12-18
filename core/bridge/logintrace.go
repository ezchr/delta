package bridge

import (
	"sync"
	"time"

	"github.com/sandertv/gophertunnel/minecraft"
)

// With debug_packets set, every packet a Bedrock connection receives before it is spawned is
// logged with its id, size and time since the first one, so a login that stalls shows the last
// step the server took. Spawned connections are left out (loginSpawned).
var loginTrace sync.Map // *minecraft.Conn -> time.Time (first packet), or spawnedMark

type spawnedMark struct{}

func loginSpawned(conn *minecraft.Conn) {
	if debugPackets {
		loginTrace.Store(conn, spawnedMark{})
	}
}

func init() {
	prev := minecraft.ReceiveHook
	minecraft.ReceiveHook = func(conn *minecraft.Conn, id uint32, payload []byte) {
		if prev != nil {
			prev(conn, id, payload)
		}
		if !debugPackets || cfg.Log == nil {
			return
		}
		v, _ := loginTrace.LoadOrStore(conn, time.Now())
		start, ok := v.(time.Time)
		if !ok {
			return
		}
		stages := ""
		for _, st := range conn.LoginStages() {
			stages += st.Name + " "
		}
		cfg.Log.Info("bedrock login packet", "id", id, "bytes", len(payload),
			"at", time.Since(start).Round(time.Millisecond), "stages", stages)
	}
}
