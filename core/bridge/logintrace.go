package bridge

import (
	"bytes"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sandertv/gophertunnel/minecraft"
	"github.com/sandertv/gophertunnel/minecraft/protocol"
	"github.com/sandertv/gophertunnel/minecraft/protocol/packet"
)

// loginTraceOn: debug_packets, or a file named debug_login in the plugin's data folder (so it
// turns on without changing Beacon's settings). The file counts only while it is fresh
// (debugLoginFor since it was last touched): a file left behind after a debugging session once
// traced every packet of every player into Beacon's log for a day. Touch it again to keep going.
func loginTraceOn() bool {
	if debugPackets {
		return true
	}
	return debugLoginFresh(os.Getenv("BEACON_PLUGIN_DATA"), time.Now())
}

// debugLoginFor is how long a touched debug_login file keeps the trace on.
const debugLoginFor = 2 * time.Hour

// debugLoginFresh: dir holds a debug_login file touched within debugLoginFor of now.
func debugLoginFresh(dir string, now time.Time) bool {
	if dir == "" {
		return false
	}
	st, err := os.Stat(filepath.Join(dir, "debug_login"))
	return err == nil && now.Sub(st.ModTime()) < debugLoginFor
}

// traceOn is loginTraceOn looked up at most every 5 seconds (a stat), so the file can be added
// or removed while the plugin runs without a stat on every packet.
func traceOn() bool {
	now := time.Now().UnixNano()
	if last := traceAt.Load(); now-last < int64(5*time.Second) && last != 0 {
		return traceVal.Load()
	}
	v := loginTraceOn()
	traceVal.Store(v)
	traceAt.Store(now)
	return v
}

var (
	traceAt  atomic.Int64
	traceVal atomic.Bool
)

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

// endgateTrace logs the first reads and writes of an endgate NetherNet connection (with the login
// trace on), so a login that gets no answer shows whether any bytes came back.
type endgateTrace struct {
	mu            sync.Mutex
	reads, writes int
	batches       int
	start         time.Time
}

func (t *endgateTrace) note(dir string, n int, err error) {
	if cfg.Log == nil || !traceOn() {
		return
	}
	t.mu.Lock()
	if t.start.IsZero() {
		t.start = time.Now()
	}
	c := &t.reads
	if dir == "write" {
		c = &t.writes
	}
	*c++
	k, at := *c, time.Since(t.start).Round(time.Millisecond)
	t.mu.Unlock()
	if k <= 12 || err != nil {
		cfg.Log.Info("nethernet login io", "dir", dir, "n", k, "bytes", n, "at", at, "err", err)
	}
}

// ids logs the packet ids of the first 300 batches written (a server that kicks a bridged
// player for a packet it cannot read names no id; this shows what was sent).
func (t *endgateTrace) ids(b, header []byte) {
	t.mu.Lock()
	t.batches++
	k := t.batches
	t.mu.Unlock()
	if k > 300 || cfg.Log == nil || !traceOn() || !bytes.HasPrefix(b, header) || len(b) < len(header)+1 {
		return
	}
	body := b[len(header):]
	comp, ok := packet.CompressionByID(uint16(body[0]))
	if !ok {
		cfg.Log.Info("nethernet sent", "n", k, "compression", body[0], "bytes", len(b))
		return
	}
	batch, err := comp.Decompress(body[1:], 64<<20)
	if err != nil {
		return
	}
	var ids []uint32
	r := bytes.NewReader(batch)
	for r.Len() > 0 {
		var n uint32
		if protocol.Varuint32(r, &n) != nil || int(n) > r.Len() {
			break
		}
		pk := make([]byte, n)
		_, _ = r.Read(pk)
		var h packet.Header
		if h.Read(bytes.NewReader(pk)) == nil {
			ids = append(ids, h.PacketID)
		}
	}
	cfg.Log.Info("nethernet sent", "n", k, "ids", ids, "at", time.Since(t.start).Round(time.Millisecond))
}
