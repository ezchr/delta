package bridge

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"

	"delta/core/internal/blocks"

	"github.com/google/uuid"
	"github.com/sandertv/gophertunnel/minecraft"
	"github.com/sandertv/gophertunnel/minecraft/nbt"
	"github.com/sandertv/gophertunnel/minecraft/protocol"
	"github.com/sandertv/gophertunnel/minecraft/resource"
)

// Converting a server's packs ahead of the first join, with no login: a bridge next to its
// server (bds_dir, the plugin) reads the packs from the server's folders, and the items and
// blocks the conversion also needs are the ones the last join saw, kept in the data folder. At
// the start the packs are converted again in the background, so the first player after a restart
// gets the Java pack at once. A server whose packs or content changed is converted at its next
// join, as before, and remembered for the next start.

// packWarm is what the last join with packs saw.
type packWarm struct {
	Packs  []string // uuid_version, in the connection's order
	Stack  []string
	Items  []protocol.ItemEntry
	Blocks []protocol.BlockEntry
	Hashes bool
}

func packWarmPath() string {
	if packCfg().dir == "" {
		return ""
	}
	return filepath.Join(packCfg().dir, "warm.nbt")
}

// rememberPacks keeps what a join's conversion used, when its packs are the server's own (read
// from its folders): what the next start converts ahead of time.
func rememberPacks(packs []*resource.Pack, stack []string, gd minecraft.GameData) {
	path := packWarmPath()
	if path == "" {
		return
	}
	if _, ok := packCache().(*localPackCache); !ok {
		return
	}
	w := packWarm{Stack: stack, Blocks: gd.CustomBlocks, Hashes: gd.UseBlockNetworkIDHashes}
	for _, pk := range packs {
		if !serverHasPack(pk.UUID(), pk.Version()) {
			return // a pack only the connection had: nothing to read at the start
		}
		w.Packs = append(w.Packs, pk.UUID().String()+"_"+pk.Version())
	}
	for _, it := range gd.Items {
		if it.ComponentBased && !strings.HasPrefix(it.Name, "minecraft:") {
			w.Items = append(w.Items, it)
		}
	}
	b, err := nbt.MarshalEncoding(w, nbt.LittleEndian)
	if err != nil {
		return
	}
	if old, err := os.ReadFile(path); err == nil && bytes.Equal(old, b) {
		return
	}
	tmp := path + ".tmp"
	if os.WriteFile(tmp, b, 0o644) == nil {
		_ = os.Rename(tmp, path)
	}
}

// warmJavaPack converts the packs the last join used, in the background (after the server's
// packs are read: prewarmPacks). It is one conversion at a time, like a join's.
func warmJavaPack(c *localPackCache) {
	path := packWarmPath()
	if path == "" {
		return
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var w packWarm
	if nbt.UnmarshalEncoding(b, &w, nbt.LittleEndian) != nil || len(w.Packs) == 0 {
		return
	}
	var packs []*resource.Pack
	for _, k := range w.Packs {
		id, ver, _ := strings.Cut(k, "_")
		u, err := uuid.Parse(id)
		if err != nil || !serverHasPack(u, ver) {
			return // the server's packs changed: its next join converts them
		}
		pk, err := c.Load(context.Background(), minecraft.ResourcePackCacheKey{UUID: u, Version: ver})
		if err != nil {
			return
		}
		packs = append(packs, pk)
	}
	pal, err := blocks.NewPalette(w.Blocks, w.Hashes)
	if err != nil {
		return
	}
	start := time.Now()
	slots, state := freeSlots(pal)
	if buildJavaPack(cfg.Log, packs, w.Stack, w.Items, w.Blocks, slots, state, playerSettings{}.menu()) != nil && cfg.Log != nil {
		cfg.Log.Info("server packs converted ahead of the first join", "packs", len(packs), "took", time.Since(start).Round(time.Millisecond))
	}
}
