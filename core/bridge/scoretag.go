package bridge

import (
	"github.com/ezchr/go-mcjava/latest"
	"github.com/sandertv/gophertunnel/minecraft/protocol"
	"github.com/sandertv/gophertunnel/minecraft/protocol/packet"
)

// Score tags: the line a Bedrock server shows under a player's name (Dragonfly's SetScoreTag,
// health hearts for one) is entity data, which Java has no field for. Java's below_name slot shows
// a line under player names, and a score there can carry a fixed text of its own, so each
// player's score tag becomes their score in an objective of Delta's own (empty title) shown in
// that slot. A server that puts an objective of its own in below_name keeps the slot. A player
// whose name tag is a text display has the line in that display (entities_nametags.go): Java
// draws the slot as part of the name tag, which is hidden then.

const scoreTagObjective = "delta_scoretag"

type scoreTags struct {
	text   map[int64]string // by unique id
	holder map[int64]string // the holder the client has the line under
	shown  bool             // the objective is on the client
}

func (sb *scoreboard) tagState() *scoreTags {
	if sb.tags == nil {
		sb.tags = &scoreTags{text: map[int64]string{}, holder: map[int64]string{}}
	}
	return sb.tags
}

// serverBelowName reports whether the server shows an objective of its own under names.
func (sb *scoreboard) serverBelowName() bool {
	for _, o := range sb.objectives {
		if o.slots[2] {
			return true
		}
	}
	return false
}

// setScoreTag takes a player's score tag (from their entity data).
func (p *Player) setScoreTag(uniq int64, tag string) {
	st := p.board().tagState()
	if st.text[uniq] == tag {
		return
	}
	if tag == "" {
		delete(st.text, uniq)
	} else {
		st.text[uniq] = tag
	}
	p.sendScoreTag(uniq)
	if e := p.entityByUnique(uniq); e != nil {
		p.updateNameTag(e)
	}
}

// scoreTag is the score tag of the player uniq, "" if none.
func (p *Player) scoreTag(uniq int64) string {
	if p.sb == nil || p.sb.tags == nil {
		return ""
	}
	return oneLine(p.sb.tags.text[uniq])
}

// sendScoreTag sends a player's line as it is known now.
func (p *Player) sendScoreTag(uniq int64) {
	sb := p.board()
	st := sb.tagState()
	if sb.serverBelowName() {
		return
	}
	tag := st.text[uniq]
	n, ok := p.lookupScoreName(uniq, true)
	if !ok {
		return // sent when the player's name is known (scoreTagsNamed)
	}
	if old := st.holder[uniq]; old != "" && (old != n.holder || tag == "") {
		p.resetScore(old, scoreTagObjective)
		delete(st.holder, uniq)
	}
	if tag == "" {
		return
	}
	if !st.shown {
		w := p.pk()
		w.String(scoreTagObjective)
		w.Byte(0)
		writeText(w, "")
		w.VarInt(0)   // integer
		w.Bool(false) // no format of its own: each score has its text
		p.send(latest.ClientboundPlaySetObjective, w)
		p.sendDisplayObjective(2, scoreTagObjective)
		st.shown = true
	}
	w := p.pk()
	w.String(n.holder)
	w.String(scoreTagObjective)
	w.VarInt(0)
	w.Bool(false) // no display name: the slot shows the score's text after the name line
	w.Bool(true)
	w.VarInt(2) // fixed: the score tag
	writeText(w, oneLine(tag))
	p.send(latest.ClientboundPlaySetScore, w)
	st.holder[uniq] = n.holder
}

// scoreTagsNamed sends the lines of players whose names just became known.
func (p *Player) scoreTagsNamed() {
	if p.sb == nil || p.sb.tags == nil {
		return
	}
	for uniq := range p.sb.tags.text {
		if _, sent := p.sb.tags.holder[uniq]; !sent {
			p.sendScoreTag(uniq)
		}
	}
}

// removeScoreTags takes Delta's objective off the client (a new server).
func (p *Player) removeScoreTags() {
	if p.sb == nil || p.sb.tags == nil || !p.sb.tags.shown {
		return
	}
	w := p.pk()
	w.String(scoreTagObjective)
	w.Byte(1)
	p.send(latest.ClientboundPlaySetObjective, w)
}

func init() {
	OnBedrock(packet.IDAddPlayer, func(p *Player, pk *packet.AddPlayer) {
		if tag, ok := pk.EntityMetadata[protocol.EntityDataKeyScore].(string); ok {
			p.setScoreTag(pk.AbilityData.EntityUniqueID, tag)
		}
	})
	OnBedrock(packet.IDSetActorData, func(p *Player, pk *packet.SetActorData) {
		tag, ok := pk.EntityMetadata[protocol.EntityDataKeyScore].(string)
		if !ok || p.ents == nil {
			return
		}
		if en := p.ents.shown[pk.EntityRuntimeID]; en != nil && en.bedrock == "minecraft:player" {
			p.setScoreTag(en.uniq, tag)
		}
	})
	OnBedrock(packet.IDPlayerList, func(p *Player, pk *packet.PlayerList) {
		for _, en := range pk.Entries {
			if en.ActionType == protocol.PlayerListActionAdd {
				p.scoreTagsNamed()
				return
			}
		}
	})
}
