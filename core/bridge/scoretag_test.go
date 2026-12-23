package bridge

import (
	"strings"
	"testing"

	"github.com/ezchr/go-mcjava/latest"
	"github.com/ezchr/go-mcjava/version"
	"github.com/google/uuid"
	"github.com/sandertv/gophertunnel/minecraft/protocol"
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

// A name with colours inside it is a text display, and Java hides what belongs to the name tag: the line goes with it.
func TestScoreTagOnTagDisplay(t *testing.T) {
	p, take := soundPlayer(t, version.Newest)
	id := uuid.New()
	p.ents.tab[id] = &tabEntry{id: id, name: "Steve", uniq: -5, listed: true, sent: true}
	e := &entity{id: 7, rid: 5, uniq: -5, uuid: id, bedrock: "minecraft:player", t: entityTypes["minecraft:player"], spawned: true,
		meta: protocol.EntityMetadata{protocol.EntityDataKeyName: "§bSt§9eve"}}
	p.ents.shown[5] = e
	p.ents.byUnique[-5] = 5
	p.updateNameTag(e)
	if take(); e.tag.text != "§bSt§9eve" {
		t.Fatalf("display %q", e.tag.text)
	}
	p.setScoreTag(-5, "§c❤ 20")
	if take(); e.tag.text != "§bSt§9eve\n§r§c❤ 20" {
		t.Fatalf("display with the line %q", e.tag.text)
	}
	p.setScoreTag(-5, "§c❤ 5")
	if take(); e.tag.text != "§bSt§9eve\n§r§c❤ 5" {
		t.Fatalf("display with the new line %q", e.tag.text)
	}
	e.meta[protocol.EntityDataKeyName] = "§bSteve"
	p.updateNameTag(e)
	if take(); e.tag.display != 0 {
		t.Fatal("a plain name kept its display")
	}
}
