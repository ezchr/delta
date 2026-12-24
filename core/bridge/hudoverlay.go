package bridge

import (
	"cmp"

	"github.com/ezchr/delta/bedrockpack/javapack"

	"github.com/ezchr/go-mcjava/latest"
	"github.com/ezchr/go-mcjava/text"
	"github.com/ezchr/go-mcjava/wire"
	"github.com/sandertv/gophertunnel/minecraft/protocol/packet"
)

// HUD overlays: the pictures and texts a pack adds to its HUD (ui/hud_screen.json), drawn on Java
// where the pack has them (javapack/hudoverlay.go makes the fonts and the shader that places them).
// The whole overlay is one line in the action bar: sent again whenever a value it shows changes and
// every two seconds before Java fades it. A text of the server's own for the action bar is in the same line after the overlay, in the middle as usual, for as long as
// Java would show it alone.
//
// The values are the server's: the last title, subtitle and action bar text it sent, which the
// pack's bindings read (#hud_title_text_string ...), markers and all, as on Bedrock.

// A Java action bar text stays 60 ticks, the last 20 fading: the overlay is sent again before it
// fades, and a server's own text is in it for its whole time.
const (
	hudBarEvery = 40
	hudBarReal  = 60
)

type hudOverlayState struct {
	globals javapack.HudGlobals
	bar     string         // the server's action bar text
	barAge  int            // ticks since bar was sent
	wait    int            // ticks until the line is sent again
	last    []byte         // the line last sent
	left    map[string]int // ticks a title, action bar or tip text the overlay draws is still shown
	stay    int            // how long a title stays (0: as the game does)
	on      bool           // the line is on screen

	spawn, death hudPoint // where the compasses point (huditems.go)
}

// hudOverlay is the current pack's overlay, nil when there is none or the client did not load it.
func (p *Player) hudOverlay() *javapack.HudOverlay {
	jp := p.packFor()
	if jp == nil || jp.res.HudOverlay == nil || len(jp.res.HudOverlay.Elems) == 0 {
		return nil
	}
	if p.packs.sent == nil || p.packs.sent.sha != jp.sha || p.packs.status != packLoaded {
		return nil
	}
	return jp.res.HudOverlay
}

// hudOverlayOrComing is hudOverlay, or the overlay of the pack the client is still loading: its
// texts are not shown as plain ones for the time until then.
func (p *Player) hudOverlayOrComing() *javapack.HudOverlay {
	if ov := p.hudOverlay(); ov != nil {
		return ov
	}
	if jp := p.packFor(); jp != nil && jp.res.HudOverlay != nil && len(jp.res.HudOverlay.Elems) > 0 && p.packPending() {
		return jp.res.HudOverlay
	}
	return nil
}

// overlayTitle keeps a title, subtitle or action bar text the overlay may show.
func (p *Player) overlayTitle(pk *packet.SetTitle, t string) {
	if p.packFor() == nil {
		return
	}
	st := &p.hudOv
	if st.globals == nil {
		st.globals = javapack.HudGlobals{}
	}
	switch pk.ActionType {
	case packet.TitleActionSetTitle, packet.TitleActionTitleTextObject:
		st.globals["#hud_title_text_string"] = t
	case packet.TitleActionSetSubtitle, packet.TitleActionSubtitleTextObject:
		st.globals["#hud_subtitle_text_string"] = t
	case packet.TitleActionSetActionBar, packet.TitleActionActionbarTextObject:
		st.globals["#hud_actionbar_text_string"] = t
	case packet.TitleActionClear, packet.TitleActionReset:
		delete(st.globals, "#hud_title_text_string")
		delete(st.globals, "#hud_subtitle_text_string")
	case packet.TitleActionSetDurations:
		st.stay = int(pk.FadeInDuration + pk.RemainDuration + pk.FadeOutDuration)
		return
	default:
		return
	}
	if t != "" {
		switch pk.ActionType {
		case packet.TitleActionSetTitle, packet.TitleActionTitleTextObject:
			p.overlayStays(javapack.HudTitle, cmp.Or(st.stay, hudTitleStay))
		case packet.TitleActionSetActionBar, packet.TitleActionActionbarTextObject:
			p.overlayStays(javapack.HudActionbar, hudBarReal)
		}
	}
	p.drawHudOverlay(false)
}

// hudTitleStay is how long a title is shown when the server does not say: fading in, there, fading out.
const hudTitleStay = 10 + 70 + 20

// overlayStays starts the time a text the overlay draws is shown for, when the client takes it away.
func (p *Player) overlayStays(kind string, ticks int) {
	if ov := p.hudOverlay(); ov != nil {
		if draws, fades := ov.DrawsText(kind); draws && fades {
			if p.hudOv.left == nil {
				p.hudOv.left = map[string]int{}
			}
			p.hudOv.left[kind] = ticks
		}
	}
}

// overlayTip shows a tip message in the pack's HUD; false when the pack has no place of its own
// for it.
func (p *Player) overlayTip(s string) bool {
	ov := p.hudOverlay()
	if ov == nil {
		return false
	}
	if draws, _ := ov.DrawsText(javapack.HudTip); !draws {
		return false
	}
	if p.hudOv.globals == nil {
		p.hudOv.globals = javapack.HudGlobals{}
	}
	p.hudOv.globals[javapack.HudGlobal(javapack.HudTip)] = s
	p.overlayStays(javapack.HudTip, hudBarReal)
	p.drawHudOverlay(false)
	return true
}

// overlayActionBar shows s in the action bar with the overlay; false when there is no overlay
// (s is sent as it is).
func (p *Player) overlayActionBar(s string) bool {
	if p.hudOverlay() == nil {
		return false
	}
	p.hudOv.bar, p.hudOv.barAge = s, 0
	p.drawHudOverlay(true)
	return true
}

// drawHudOverlay sends the overlay's line if it changed (always: again).
func (p *Player) drawHudOverlay(always bool) {
	ov := p.hudOverlay()
	st := &p.hudOv
	if ov == nil {
		if st.on {
			st.on, st.last = false, nil
			w := p.pk()
			text.WriteString(w, "")
			p.send(latest.ClientboundPlaySetActionBarText, w)
		}
		return
	}
	bar := st.bar
	if st.barAge >= hudBarReal {
		bar = ""
	}
	if ov.Moving() {
		p.hudItemFrames()
	}
	pieces := ov.Pieces(st.globals, bar)
	if w := ov.Wants(); len(w) > 0 {
		addHudWants(w) // packwants.go: made for the next conversion
	}
	w := p.pk()
	start := len(w.B)
	writeHudLine(w, pieces)
	line := w.B[start:]
	if !always && st.on && string(line) == string(st.last) {
		return
	}
	st.last = append(st.last[:0], line...)
	st.on, st.wait = true, hudBarEvery
	p.send(latest.ClientboundPlaySetActionBarText, w)
}

// writeHudLine writes the pieces as one text component: {"text": "", "extra": [...]}.
func writeHudLine(w *wire.Writer, pieces []javapack.HudPiece) {
	w.Byte(text.TagCompound)
	text.StringTag(w, "text", "")
	if len(pieces) > 0 {
		text.ListStart(w, "extra", text.TagCompound, len(pieces))
		for _, pc := range pieces {
			text.StringTag(w, "text", pc.Text)
			if pc.Font != "" {
				text.StringTag(w, "font", pc.Font)
			}
			if pc.Color != "" {
				text.StringTag(w, "color", pc.Color)
			}
			if pc.NoShadow {
				text.IntTag(w, "shadow_color", 0)
			}
			w.Byte(text.TagEnd)
		}
	}
	w.Byte(text.TagEnd)
}

func hudOverlayTick(p *Player) {
	st := &p.hudOv
	if !st.on && p.hudOverlay() == nil {
		return
	}
	if st.bar != "" {
		if st.barAge++; st.barAge == hudBarReal {
			p.drawHudOverlay(true) // the server's text is over
			return
		}
	}
	for kind, n := range st.left {
		if st.left[kind] = n - 1; n <= 1 {
			delete(st.left, kind)
			delete(st.globals, javapack.HudGlobal(kind))
			p.drawHudOverlay(false)
		}
	}
	if st.wait--; st.wait <= 0 {
		p.drawHudOverlay(true)
	} else if st.wait%2 == 0 && p.hudItemsMoved() {
		p.drawHudOverlay(false)
	}
}

func init() {
	OnTick(hudOverlayTick)
	OnReset(func(p *Player, newConn bool) {
		if newConn {
			p.hudOv = hudOverlayState{}
		}
	})
}
