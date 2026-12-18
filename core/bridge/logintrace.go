package bridge

import (
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/sandertv/gophertunnel/minecraft"
)

// loginTraceOn: debug_packets, or a file named debug_login in the plugin's data folder (so a
// plugin restart can turn it on without changing Beacon's settings).
func loginTraceOn() bool {
	if debugPackets {
		return true
	}
	d := os.Getenv("BEACON_PLUGIN_DATA")
	if d == "" {
		return false
	}
	_, err := os.Stat(filepath.Join(d, "debug_login"))
	return err == nil
}

var traceOn = sync.OnceValue(loginTraceOn)

// With debug_packets set, every packet a Bedrock connection receives before it is spawned is
// logged with its id, size and time since the first one, so a login that stalls shows the last
// step the server took. Spawned connections are left out (loginSpawned).
var loginTrace sync.Map // *minecraft.Conn -> time.Time (first packet), or spawnedMark

type spawnedMark struct{}

func loginSpawned(conn *minecraft.Conn) {
	if traceOn() {
		loginTrace.Store(conn, spawnedMark{})
	}
}

func init() {
	prev := minecraft.ReceiveHook
	minecraft.ReceiveHook = func(conn *minecraft.Conn, id uint32, payload []byte) {
		if prev != nil {
			prev(conn, id, payload)
		}
		if cfg.Log == nil || !traceOn() {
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
