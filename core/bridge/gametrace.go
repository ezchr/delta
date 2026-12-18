package bridge

import (
	"fmt"
	"sync"
	"time"

	"github.com/sandertv/gophertunnel/minecraft/protocol/packet"
)

// With the login trace on (logintrace.go: debug_packets or the debug_login file), in-game packets
// are logged too: every Java packet the player sends, the Bedrock packets the bridge sends and
// the server's answers, the ones about blocks, items and equipment in full (cut at 700
// characters), every other kind at most a few times a second.

var gameTraceRate sync.Map // string -> *rateSlot

type rateSlot struct {
	mu    sync.Mutex
	start time.Time
	n     int
}

// traceAllow reports whether one more line of kind k fits this second (5 a second).
func traceAllow(k string) bool {
	v, _ := gameTraceRate.LoadOrStore(k, &rateSlot{})
	s := v.(*rateSlot)
	s.mu.Lock()
	defer s.mu.Unlock()
	if time.Since(s.start) > time.Second {
		s.start, s.n = time.Now(), 0
	}
	s.n++
	return s.n <= 5
}

func traceFull(pk packet.Packet) bool {
	switch pk.(type) {
	case *packet.InventoryTransaction, *packet.MobEquipment, *packet.MobArmourEquipment,
		*packet.ItemStackRequest, *packet.ItemStackResponse, *packet.InventorySlot,
		*packet.InventoryContent, *packet.UpdateBlock, *packet.PlayerAction, *packet.Interact,
		*packet.ContainerOpen, *packet.ContainerClose, *packet.CorrectPlayerMovePrediction,
		*packet.PlayerHotBar, *packet.LevelSoundEvent, *packet.UpdateBlockSynced:
		return true
	case *packet.PlayerAuthInput:
		a := pk.(*packet.PlayerAuthInput)
		if v, ok := a.BlockActions.Value(); ok && len(v) > 0 {
			return true
		}
		_, item := a.ItemInteractionData.Value()
		_, stack := a.ItemStackRequest.Value()
		return item || stack
	}
	return false
}

func cut(s string) string {
	if len(s) > 700 {
		return s[:700] + "..."
	}
	return s
}

func (p *Player) traceBedrock(dir string, pk packet.Packet) {
	if cfg.Log == nil || !traceOn() {
		return
	}
	name := fmt.Sprintf("%T", pk)
	if traceFull(pk) {
		cfg.Log.Info("game packet", "dir", dir, "player", p.name, "type", name, "pk", cut(fmt.Sprintf("%+v", pk)))
		return
	}
	if _, ok := pk.(*packet.PlayerAuthInput); ok {
		return // every tick
	}
	if traceAllow(dir + name) {
		cfg.Log.Info("game packet", "dir", dir, "player", p.name, "type", name)
	}
}

func (p *Player) traceJava(id int32, body []byte) {
	if cfg.Log == nil || !traceOn() {
		return
	}
	if !traceAllow(fmt.Sprint("java", id)) {
		return
	}
	b := body
	if len(b) > 48 {
		b = b[:48]
	}
	cfg.Log.Info("game packet", "dir", "java>delta", "player", p.name, "id", fmt.Sprintf("0x%02x", id), "bytes", len(body), "head", fmt.Sprintf("%x", b))
}
