package bridge

import (
	"strings"
	"testing"

	"github.com/ezchr/go-mcjava/latest"
	"github.com/ezchr/go-mcjava/version"
	"github.com/google/uuid"
)

func TestScoreTagBelowName(t *testing.T) {
	p, take := soundPlayer(t, version.Newest)
	id := uuid.New()
	p.ents.tab[id] = &tabEntry{id: id, name: "Steve", uniq: -5, listed: true}
	p.setScoreTag(-5, "§c❤❤❤ 20")
	out := take()
	ids := []int32{}
	for _, o := range out {
		ids = append(ids, o.id)
	}
	if len(out) != 3 || out[0].id != latest.ClientboundPlaySetObjective || out[1].id != latest.ClientboundPlaySetDisplayObjective || out[2].id != latest.ClientboundPlaySetScore {
		t.Fatalf("packets %v", ids)
	}
	if b := string(out[2].w.B); !strings.Contains(b, "Steve") || !strings.Contains(b, "20") {
		t.Error("score lacks the holder or the tag")
	}
	p.setScoreTag(-5, "§c❤ 5")
	if out := take(); len(out) != 1 || out[0].id != latest.ClientboundPlaySetScore {
		t.Fatalf("update: %d packets", len(out))
	}
	p.setScoreTag(-5, "")
	if out := take(); len(out) != 1 || out[0].id != latest.ClientboundPlayResetScore {
		t.Fatalf("clear: %d packets", len(out))
	}
	// An unknown player's line waits for the name.
	p.setScoreTag(-9, "x")
	if out := take(); len(out) != 0 {
		t.Fatalf("unnamed: %d packets", len(out))
	}
	id2 := uuid.New()
	p.ents.tab[id2] = &tabEntry{id: id2, name: "Alex", uniq: -9, listed: true}
	p.scoreTagsNamed()
	if out := take(); len(out) != 1 {
		t.Fatalf("named later: %d packets", len(out))
	}
}
