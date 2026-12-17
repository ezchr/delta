package bridge

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/ezchr/delta/bedrockpack/javapack"

	"github.com/ezchr/go-mcjava/version"
	"github.com/sandertv/gophertunnel/minecraft/protocol"
	"github.com/sandertv/gophertunnel/minecraft/protocol/packet"
)

// chainMetas are the actor data an entity is spawned with: none, every flag set, and the usual
// keys with values that pick the type-specific branches.
func chainMetas() []protocol.EntityMetadata {
	return []protocol.EntityMetadata{
		{},
		{protocol.EntityDataKeyFlags: int64(-1), protocol.EntityDataKeyFlagsTwo: int64(-1),
			protocol.EntityDataKeyVariant: int32(1), protocol.EntityDataKeyMarkVariant: int32(1),
			protocol.EntityDataKeyColorIndex: byte(1), protocol.EntityDataKeyAirSupply: int16(100),
			protocol.EntityDataKeyAlwaysShowNameTag: byte(1), protocol.EntityDataKeyName: "x",
			protocol.EntityDataKeyOwner: int64(-100)},
	}
}

// TestEntityDataFitsChain spawns every actor kind the bridge shows (each boat wood, and every Java
// type as a custom actor's stand-in) for a client of every version, as the Java type that version
// is sent, and fails for each entity data field whose class is not in that type's chain (edStrict
// makes the lookup panic).
func TestEntityDataFitsChain(t *testing.T) {
	edStrict = true
	defer func() { edStrict = false }()
	type kase struct {
		bedrock string
		variant int32 // boats: the wood
		stand   string
	}
	var cases []kase
	for b, et := range entityTypes {
		if et.java == "" {
			continue
		}
		n := 1
		switch b {
		case "minecraft:boat":
			n = len(boatTypes)
		case "minecraft:chest_boat":
			n = len(chestBoatTypes)
		}
		for v := 0; v < n; v++ {
			cases = append(cases, kase{bedrock: b, variant: int32(v)})
		}
	}
	javaEntityType("") // fill javaKinds
	for j := range javaKinds {
		cases = append(cases, kase{bedrock: "test:standin", stand: j})
	}
	slices.SortFunc(cases, func(a, b kase) int {
		return strings.Compare(fmt.Sprint(a), fmt.Sprint(b))
	})
	var bad []string
	for _, v := range []*version.Version{version.V776, version.V777, version.Newest} {
		for _, c := range cases {
			for mi, m0 := range chainMetas() {
				p, _ := soundPlayer(t, v)
				m := protocol.EntityMetadata{}
				for k, x := range m0 {
					m[k] = x
				}
				if c.stand == "" && strings.HasSuffix(c.bedrock, "boat") {
					m[protocol.EntityDataKeyVariant] = c.variant
				}
				pk := &packet.AddActor{EntityType: c.bedrock, EntityRuntimeID: 500, EntityUniqueID: -500, EntityMetadata: m,
					Attributes: []protocol.AttributeValue{{Name: "minecraft:health", Value: 10, Max: 20}}}
				func() {
					defer func() {
						if r := recover(); r != nil {
							bad = append(bad, fmt.Sprintf("%s %v meta#%d: %v", v.Name, c, mi, r))
						}
					}()
					if c.stand == "" {
						p.addActor(pk)
						if e := p.ents.shown[500]; e != nil {
							p.sendEntityData(e, true)
						}
						return
					}
					et, _ := javaEntityType(c.stand)
					if v.BuiltinID("minecraft:entity_type", et.java) < 0 {
						return
					}
					e := &entity{rid: 500, uniq: -500, bedrock: c.bedrock, t: et, java: et.java, uuid: entityUUID(500),
						meta: m, stand: &standIn{def: &javapack.StandIn{Java: et.java}, skin: -1}}
					e.flags, _ = m[protocol.EntityDataKeyFlags].(int64)
					e.flags2, _ = m[protocol.EntityDataKeyFlagsTwo].(int64)
					if p.trackEntity(e) {
						p.showEntity(e)
						p.sendStandInData(e, true)
					}
				}()
			}
		}
	}
	for _, b := range bad {
		t.Error(b)
	}
	t.Logf("%d cases x 3 versions x %d metas", len(cases), len(chainMetas()))
}
