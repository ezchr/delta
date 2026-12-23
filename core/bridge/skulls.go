package bridge

import (
	"crypto/md5"
	"encoding/base64"

	"delta/core/internal/blocks"

	jitem "github.com/ezchr/go-mcjava/item"
	"github.com/ezchr/go-mcjava/text"
	"github.com/ezchr/go-mcjava/wire"
)

// Geyser's skinned player heads (blocks.SkullSkin) as Java player heads: the client fetches the skin itself
// from the texture the name has.

// skullTextures is the "textures" property of a skin's hash.
func skullTextures(hash string) string {
	return base64.StdEncoding.EncodeToString([]byte(`{"textures":{"SKIN":{"url":"http://textures.minecraft.net/texture/` + hash + `"}}}`))
}

// setSkull makes js a player head with the skin.
func setSkull(js *jitem.Stack, hash string) {
	js.ID = javaPlayerHead
	js.SetProfile(&jitem.Profile{Complete: true, HasID: true, ID: md5.Sum([]byte(hash)), Name: "Head",
		Properties: []jitem.ProfileProperty{{Name: "textures", Value: skullTextures(hash)}}})
}

// blockEntityNBT is beNBT, with the skin of a skinned head.
func (p *Player) blockEntityNBT(idx uint32, typ string, be map[string]any) []byte {
	hash := blocks.SkullSkin(p.world.pal.Name(idx))
	if hash == "" {
		return p.beNBT(typ, be)
	}
	var w wire.Writer
	w.Byte(text.TagCompound)
	text.Key(&w, text.TagCompound, "profile")
	text.ListStart(&w, "properties", text.TagCompound, 1)
	text.StringTag(&w, "name", "textures")
	text.StringTag(&w, "value", skullTextures(hash))
	w.Byte(0) // property
	w.Byte(0) // profile
	w.Byte(0) // root
	return w.B
}
