package bridge

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
)

// The sizes the client's own textures were wanted at on drawn screens and the pack had no glyph
// of (javapack.DrawAtlas.Wants). They are kept in the data folder and made at the next
// conversion: a pack carries the sizes its server's forms use, not every texture at every size
// (thousands of font providers the client loads at every join). Until then the nearest size it
// has is drawn.

var wantsMu sync.Mutex

func iconWantsPath() string {
	if packCfg().dir == "" {
		return ""
	}
	return filepath.Join(packCfg().dir, "icon_wants.txt")
}

// iconWants are the kept wants, sorted.
func iconWants() []string {
	p := iconWantsPath()
	if p == "" {
		return nil
	}
	wantsMu.Lock()
	defer wantsMu.Unlock()
	b, _ := os.ReadFile(p)
	var out []string
	for _, l := range strings.Split(string(b), "\n") {
		if l = strings.TrimSpace(l); l != "" {
			out = append(out, l)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// addIconWants keeps new wants.
func addIconWants(w []string) {
	p := iconWantsPath()
	if p == "" || len(w) == 0 {
		return
	}
	have := map[string]bool{}
	for _, x := range iconWants() {
		have[x] = true
	}
	var add []string
	for _, x := range w {
		if !have[x] {
			add = append(add, x)
		}
	}
	if len(add) == 0 {
		return
	}
	wantsMu.Lock()
	defer wantsMu.Unlock()
	f, err := os.OpenFile(p, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	_, _ = f.WriteString(strings.Join(add, "\n") + "\n")
	_ = f.Close()
}
