package bridge

import (
	"bytes"
	"encoding/gob"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"sync"

	"github.com/ezchr/delta/bedrockpack/javapack"
	"github.com/google/uuid"
)

// A conversion is kept next to its Java pack (packs/java/<key>.build): the Java pack's sha1, the
// block slots and everything the bridge uses of the result (javapack.EncodeResult). A restart
// then serves the Java pack for the same server packs and content without converting again.

type keptBuild struct {
	SHA   string
	ID    uuid.UUID
	Slots []javapack.Slot
	State []uint32
	Res   []byte
}

func buildPath(k string) string { return filepath.Join(packCfg().dir, "java", k+".build") }

// keepBuild keeps a new conversion for key k: written to disk, and in memory the same form a
// restart reads back (tables only; the packs' files are read again when a screen needs them), so
// that what the conversion parsed is freed.
func keepBuild(k string, b *packBuild, gameUI *javapack.Source, read func() []*javapack.Source) {
	res, err := javapack.EncodeResult(b.res)
	if err != nil {
		if cfg.Log != nil {
			cfg.Log.Warn("could not keep the converted pack's data", "err", err)
		}
		warmBuild(b.res)
		return
	}
	if !b.res.Empty() {
		saveBuild(k, b, res)
	}
	if lean, err := javapack.DecodeResult(res, func() ([]*javapack.Source, *javapack.Source) { return read(), gameUI }); err == nil {
		b.res = lean
	}
	warmBuild(b.res)
}

// warmBuild has the layout helper load the packs and prebuild their screens now.
func warmBuild(res *javapack.Result) {
	if res.Draw != nil {
		go func() {
			res.Draw.Warm()
			debug.FreeOSMemory()
		}()
	}
}

// saveBuild writes build b, its result encoded in res, for key k.
func saveBuild(k string, b *packBuild, res []byte) {
	if packCfg().dir == "" {
		return
	}
	var buf bytes.Buffer
	if gob.NewEncoder(&buf).Encode(keptBuild{b.sha, b.id, b.slots, b.state, res}) != nil {
		return
	}
	p := buildPath(k)
	tmp := p + ".tmp"
	if os.WriteFile(tmp, buf.Bytes(), 0o644) == nil {
		_ = os.Rename(tmp, p)
	}
}

var (
	lastMu     sync.Mutex
	lastBuilds = map[string]string{} // base key (all but the forms' wants) -> key of its newest build
)

func lastPath(base string) string { return filepath.Join(packCfg().dir, "java", base+".last") }

// rememberBuild notes k as the newest conversion of base.
func rememberBuild(base, k string) {
	lastMu.Lock()
	defer lastMu.Unlock()
	lastBuilds[base] = k
	if packCfg().dir != "" {
		_ = os.WriteFile(lastPath(base), []byte(k), 0o644)
	}
}

// lastBuild is the key of the newest conversion of base, "" when there is none.
func lastBuild(base string) string {
	lastMu.Lock()
	defer lastMu.Unlock()
	if k := lastBuilds[base]; k != "" {
		return k
	}
	if packCfg().dir == "" {
		return ""
	}
	b, _ := os.ReadFile(lastPath(base))
	return strings.TrimSpace(string(b))
}

// loadBuild is the conversion kept for key k, nil when there is none or its Java pack is gone.
func loadBuild(k string, sources func() ([]*javapack.Source, *javapack.Source)) *packBuild {
	if packCfg().dir == "" {
		return nil
	}
	data, err := os.ReadFile(buildPath(k))
	if err != nil {
		return nil
	}
	var kb keptBuild
	if gob.NewDecoder(bytes.NewReader(data)).Decode(&kb) != nil {
		return nil
	}
	if _, err := os.Stat(javaPackPath(kb.SHA)); err != nil {
		return nil
	}
	res, err := javapack.DecodeResult(kb.Res, sources)
	if err != nil {
		return nil
	}
	touchJavaPack(kb.SHA)
	warmBuild(res)
	return &packBuild{res: res, sha: kb.SHA, id: kb.ID, slots: kb.Slots, state: kb.State}
}
