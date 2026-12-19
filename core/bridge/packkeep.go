package bridge

import (
	"bytes"
	"encoding/gob"
	"os"
	"path/filepath"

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

func saveBuild(k string, b *packBuild) {
	if packCfg().dir == "" || b.res.Empty() {
		return
	}
	res, err := javapack.EncodeResult(b.res)
	if err != nil {
		if cfg.Log != nil {
			cfg.Log.Warn("could not keep the converted pack's data", "err", err)
		}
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
	if res.Draw != nil {
		go res.Draw.Warm() // the layout helper loads the packs and prebuilds their screens now
	}
	return &packBuild{res: res, sha: kb.SHA, id: kb.ID, slots: kb.Slots, state: kb.State}
}
