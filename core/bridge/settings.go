package bridge

import (
	"github.com/ezchr/delta/bedrockpack/javapack"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/ezchr/go-mcjava/latest"
	"github.com/ezchr/go-mcjava/text"
	"github.com/ezchr/go-mcjava/wire"
	"github.com/google/uuid"
)

// Player settings: /delta opens a dialog of the bridge's own settings for the Java player.
// They are kept per account (the profile's UUID) in <data_dir>/settings, so a rejoin keeps them.
//
// JSON UI menu size: a drawn form screen (forms_drawn.go) at the pack's own size, or laid out
// again at most javapack.SmallWidth wide, its fixed sizes scaled down, so that it fits a usual
// window (a dialog line wider than the window wraps and tears the screen apart).

// settingsCommandName is the command that opens the settings.
const settingsCommandName = "delta"

// settingsAction prefixes the id of the settings dialog's buttons: delta:set/<setting>/<value>.
const settingsAction = ProductName + ":set/"

// playerSettings is what a player chose. The zero value is the defaults.
type playerSettings struct {
	MenuSize string `json:"menu_size,omitempty"` // "" or "small": small; "original"
}

// menuSmall reports whether drawn screens use the small layout.
func (s playerSettings) menuSmall() bool { return s.MenuSize != "original" }

// menu is the menu size a pack is converted for (javapack.Input.MenuSize).
func (s playerSettings) menu() string {
	if s.menuSmall() {
		return javapack.MenuSmall
	}
	return javapack.MenuOriginal
}

var settingsMu sync.Mutex

func init() {
	LocalCommand(settingsCommandName, func(p *Player, _ []string) {
		p.mu.Lock()
		defer p.mu.Unlock()
		p.showSettings()
	})
	OnJavaStop(latest.ServerboundPlayCustomClickAction, func(p *Player, r *wireReader) (bool, error) {
		id := r.String(32767)
		rest, ok := strings.CutPrefix(id, settingsAction)
		if r.Err != nil || !ok {
			return false, nil
		}
		key, val, _ := strings.Cut(rest, "/")
		p.setSetting(key, val)
		return true, nil
	})
}

func (p *Player) settingsFile() string {
	if cfg.DataDir == "" {
		return ""
	}
	return filepath.Join(cfg.DataDir, "settings", uuid.UUID(p.profile.UUID).String()+".json")
}

// settings returns the player's settings, read from disk the first time. p.mu is held.
func (p *Player) settings() playerSettings {
	if p.sets != nil {
		return *p.sets
	}
	s := playerSettings{}
	if f := p.settingsFile(); f != "" {
		settingsMu.Lock()
		if b, err := os.ReadFile(f); err == nil {
			_ = json.Unmarshal(b, &s)
		}
		settingsMu.Unlock()
	}
	p.sets = &s
	return s
}

// setSetting is a click on a settings button. p.mu is held.
func (p *Player) setSetting(key, val string) {
	s := p.settings()
	switch key {
	case "menu_size":
		if val != "small" && val != "original" {
			return
		}
		s.MenuSize = val
	case "close":
		p.send(latest.ClientboundPlayClearDialog, p.pk())
		return
	default:
		return
	}
	p.sets = &s
	if f := p.settingsFile(); f != "" {
		settingsMu.Lock()
		_ = os.MkdirAll(filepath.Dir(f), 0o755)
		if err := writeJSON(f, s); err != nil {
			p.log.Warn("settings not saved", "file", f, "err", err)
		}
		settingsMu.Unlock()
	}
	p.showSettings()
	p.resizePack()
}

// showSettings shows the settings dialog. p.mu is held.
func (p *Player) showSettings() {
	s := p.settings()
	w := p.pk()
	w.VarInt(0) // a dialog given inline
	w.Byte(text.TagCompound)
	text.StringTag(w, "type", "minecraft:multi_action")
	title := text.Plain(ProductName + " settings")
	text.ComponentTag(w, "title", &title)
	text.BoolTag(w, "pause", false)
	text.StringTag(w, "after_action", "none")
	writeBody(w, []string{"§lJSON UI menu size§r\nHow big a server's own menu screens are drawn. Small size fits a smaller window. Changing it loads the menus again."})
	text.ListStart(w, "actions", text.TagCompound, 2)
	mark := func(on bool, name string) text.Component {
		if on {
			return bedrockText("§a> " + name + " <")
		}
		return text.Plain(name)
	}
	writeSettingButton(w, mark(!s.menuSmall(), "Original size"), "menu_size/original")
	writeSettingButton(w, mark(s.menuSmall(), "Small size"), "menu_size/small")
	text.IntTag(w, "columns", 2)
	text.Key(w, text.TagCompound, "exit_action")
	writeSettingButton(w, text.Translatable("gui.done"), "close")
	w.Byte(text.TagEnd)
	p.send(latest.ClientboundPlayShowDialog, w)
}

// writeSettingButton writes a button whose click sends delta:set/<what>.
func writeSettingButton(w *wire.Writer, label text.Component, what string) {
	text.ComponentTag(w, "label", &label)
	text.Key(w, text.TagCompound, "action")
	text.StringTag(w, "type", "minecraft:dynamic/custom")
	text.StringTag(w, "id", settingsAction+what)
	w.Byte(text.TagEnd)
	w.Byte(text.TagEnd)
}
