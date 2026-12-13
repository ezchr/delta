package bridge

import (
	"bytes"
	"testing"

	"github.com/ezchr/go-mcjava/version"
	"github.com/ezchr/go-mcjava/wire"
	"github.com/sandertv/gophertunnel/minecraft/protocol"
)

// TestZombieVillagerDataIndexes: a zombie villager's converting flag and villager data at 19 and
// 20 for 26.2 and 26.3, at 20 and 21 for 26.4 (Zombie gained DATA_FROSTBITE_CONVERSION_ID at 19;
// a 26.4 client was kicked for villager data at 20, where it has a boolean).
func TestZombieVillagerDataIndexes(t *testing.T) {
	for _, v := range []*version.Version{version.Newest, version.V777, version.V776} {
		p, _ := soundPlayer(t, v)
		e := &entity{bedrock: "minecraft:zombie_villager", meta: protocol.EntityMetadata{}}
		var w wire.Writer
		var tb dataTable
		p.writeMobData(dataWriter{&w, &tb, v, "minecraft:zombie_villager"}, e)
		conv := byte(19)
		if v.Protocol >= 778 {
			conv = 20
		}
		var want wire.Writer
		want.Byte(conv)
		want.VarInt(serBool)
		want.Bool(false)
		want.Byte(conv + 1)
		want.VarInt(serVillagerData)
		want.VarInt(2) // plains
		want.VarInt(0) // no profession
		want.VarInt(1) // level 1
		if !bytes.Equal(w.B, want.B) {
			t.Errorf("%s:\n got  % x\n want % x", v.Name, w.B, want.B)
		}
	}
}
