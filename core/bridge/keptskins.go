package bridge

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	jserver "github.com/ezchr/go-mcjava/server"
)

// Signed skins of Java players, kept by the XUID they have on the servers (<data>/javaskins/<xuid>.json).
// GeyserMC's skin database only has Bedrock players: an NPC with the skin of a Java player who is not
// online gets theirs from here.

type keptSkin struct {
	Value     string `json:"value"`
	Signature string `json:"signature"`
}

func keptSkinFile(xuid string) string {
	if cfg.DataDir == "" || xuid == "" || len(xuid) > 20 || strings.Trim(xuid, "0123456789") != "" {
		return ""
	}
	return filepath.Join(cfg.DataDir, "javaskins", xuid+".json")
}

// keepSkin keeps the player's signed skin for later NPCs.
func (p *Player) keepSkin(xuid string) {
	file := keptSkinFile(xuid)
	if file == "" {
		return
	}
	for _, pr := range p.profile.Properties {
		if pr.Name != "textures" || pr.Signature == "" {
			continue
		}
		data, _ := json.Marshal(keptSkin{pr.Value, pr.Signature})
		err := os.MkdirAll(filepath.Dir(file), 0o755)
		if err == nil {
			err = os.WriteFile(file, data, 0o644)
		}
		if err != nil {
			p.log.Warn("could not keep the player's skin", "err", err)
		}
		return
	}
}

// signedSkin is the signed Java skin of the player xuid: GeyserMC's of a Bedrock player, else the kept one of
// a Java player (nil: none).
func signedSkin(xuid string) []jserver.Property {
	if props := fetchGeyserSkin(xuid); props != nil {
		return props
	}
	file := keptSkinFile(xuid)
	if file == "" {
		return nil
	}
	data, err := os.ReadFile(file)
	var k keptSkin
	if err != nil || json.Unmarshal(data, &k) != nil || k.Value == "" || k.Signature == "" {
		return nil
	}
	return []jserver.Property{{Name: "textures", Value: k.Value, Signature: k.Signature}}
}
