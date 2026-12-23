package bridge

import (
	"bytes"
	"math"
	"strings"

	"delta/core/internal/javamap"

	jitem "github.com/ezchr/go-mcjava/item"
	"github.com/ezchr/go-mcjava/latest"
	"github.com/ezchr/go-mcjava/text"
	"github.com/ezchr/go-mcjava/version"
	"github.com/ezchr/go-mcjava/wire"
	"github.com/sandertv/gophertunnel/minecraft/protocol"
	"github.com/sandertv/gophertunnel/minecraft/protocol/packet"
)

// Entity data (set_entity_data) from the actors' Bedrock metadata, equipment (set_equipment) and
// the item stacks both need. Only the indices of the Java classes an entity type has are sent
// (entityKind): a wrong index or serializer makes the Java client drop the connection.

// Java entity data serializer ids (26.2 and 26.3 have the same).
const ()

// Java poses.
const (
	poseStanding   = 0
	poseFallFlying = 1
	poseSleeping   = 2
	poseSwimming   = 3
	poseCrouching  = 5
	poseRoaring    = 11
	poseSniffing   = 12
	poseEmerging   = 13
	poseDigging    = 14
)

// Java equipment slots.
const (
	slotMainHand = iota
	slotOffHand
	slotFeet
	slotLegs
	slotChest
	slotHead
	slotBody
	slotSaddle
)

// javaItemHook, when set, converts a Bedrock item stack for entities (milestone 3 can point it
// at its own, fuller conversion). It reports false for an empty or unknown stack.
var javaItemHook func(p *Player, st protocol.ItemStack, js *jitem.Stack) bool

func init() {
	OnBedrock(packet.IDSetActorData, func(p *Player, pk *packet.SetActorData) {
		if pk.EntityRuntimeID == p.rem.gd.EntityRuntimeID {
			return // self.go
		}
		e, ok := p.ents.shown[pk.EntityRuntimeID]
		if !ok {
			return
		}
		for k, v := range pk.EntityMetadata {
			e.meta[k] = v
		}
		yOff := e.yOffset()
		e.flags, _ = e.meta[protocol.EntityDataKeyFlags].(int64)
		e.flags2, _ = e.meta[protocol.EntityDataKeyFlagsTwo].(int64)
		// A player in or out of bed: its position is the server's minus another offset (sleep.go).
		resync := e.yOffset() != yOff
		if resync {
			e.pos[1] += yOff - e.yOffset()
		}
		propsChanged := p.applyProps(e, pk.EntityProperties)
		if _, ok := pk.EntityMetadata[protocol.EntityDataKeyLeashHolder]; ok {
			p.updateLeash(e) // also before the spawn: showEntity sends what it has then
		}
		if !e.spawned {
			return
		}
		p.sendEntityData(e, false)
		if resync {
			p.moveEntity(e, e.pos, e.yaw, e.pitch, e.head, e.onGround, true)
		}
		p.sendScale(e)
		if propsChanged && heldByProperty(e) {
			p.sendEquipment(e)
		}
		if e.t.kind&entPlayer != 0 {
			p.updateNameTag(e)
		} else {
			p.updateMobTag(e)
		}
		if _, ok := pk.EntityMetadata[protocol.EntityDataKeyFlags]; ok && e.t.kind&entMob != 0 {
			p.sendSaddle(e) // saddled is a flag on Bedrock, equipment on Java
		}
	})
	OnBedrock(packet.IDUpdateAttributes, func(p *Player, pk *packet.UpdateAttributes) {
		e, ok := p.ents.shown[pk.EntityRuntimeID]
		if !ok || !e.living() {
			return
		}
		for _, a := range pk.Attributes {
			if a.Name != "minecraft:health" {
				continue
			}
			if e.hasHealth && e.health == a.Value {
				continue // servers repeat attributes
			}
			e.health, e.hasHealth = a.Value, true
			if a.Value > 0 && e.dead && e.t.kind&entPlayer != 0 {
				p.revivePlayer(e)
				continue
			}
			if e.spawned && !e.dead {
				p.sendEntityData(e, false)
			}
		}
	})
	OnBedrock(packet.IDMobEquipment, func(p *Player, pk *packet.MobEquipment) {
		e, ok := p.ents.shown[pk.EntityRuntimeID]
		if !ok || !e.living() {
			return
		}
		slot := slotMainHand
		if pk.WindowID == protocol.WindowIDOffHand {
			slot = slotOffHand
		}
		if e.hasEquip && sameStack(e.equip[slot], pk.NewItem.Stack) {
			return // servers repeat equipment
		}
		e.equip[slot], e.hasEquip = pk.NewItem.Stack, true
		if e.spawned {
			p.sendEquipment(e)
		}
	})
	OnBedrock(packet.IDMobArmourEquipment, func(p *Player, pk *packet.MobArmourEquipment) {
		e, ok := p.ents.shown[pk.EntityRuntimeID]
		if !ok || !e.living() {
			return
		}
		if e.hasEquip && sameStack(e.equip[slotHead], pk.Helmet.Stack) && sameStack(e.equip[slotChest], pk.Chestplate.Stack) &&
			sameStack(e.equip[slotLegs], pk.Leggings.Stack) && sameStack(e.equip[slotFeet], pk.Boots.Stack) &&
			sameStack(e.equip[slotBody], pk.Body.Stack) {
			return
		}
		e.equip[slotHead] = pk.Helmet.Stack
		e.equip[slotChest] = pk.Chestplate.Stack
		e.equip[slotLegs] = pk.Leggings.Stack
		e.equip[slotFeet] = pk.Boots.Stack
		e.equip[slotBody] = pk.Body.Stack
		e.hasEquip = true
		if e.spawned {
			p.sendEquipment(e)
		}
	})
	OnReset(func(p *Player, newConn bool) {
		if newConn {
			p.ents.itemNames = nil
		}
	})
}

// dataWriter writes entity data entries, noting where each starts (for sending only the ones
// that changed).
type dataWriter struct {
	w   *wire.Writer
	t   *dataTable
	v   *version.Version // the client version: the indexes and serializers are its
	typ string           // the Java type sent for the entity ("" unknown): fields not of its classes are skipped
}

type dataTable struct {
	n     int
	index [48]byte
	start [48]uint16
}

func (d dataWriter) head(f edField) bool {
	index, ser, ok := lookupField(d.v, d.typ, f)
	if !ok {
		return false
	}
	if d.t.n < len(d.t.index) {
		d.t.index[d.t.n], d.t.start[d.t.n] = index, uint16(len(d.w.B))
		d.t.n++
	}
	d.w.Byte(index)
	d.w.VarInt(ser)
	return true
}
func (d dataWriter) byteVal(f edField, v byte) {
	if d.head(f) {
		d.w.Byte(v)
	}
}
func (d dataWriter) intVal(f edField, v int32) {
	if d.head(f) {
		d.w.VarInt(v)
	}
}
func (d dataWriter) boolVal(f edField, v bool) {
	if d.head(f) {
		d.w.Bool(v)
	}
}
func (d dataWriter) floatVal(f edField, v float32) {
	if d.head(f) {
		d.w.Float32(v)
	}
}

// varVal writes a VarInt value (an enum, a registry id, an optional int).
func (d dataWriter) varVal(f edField, v int32) {
	if d.head(f) {
		d.w.VarInt(v)
	}
}

// sendEntityData sends e's entity data: all of it (full, a spawn), else the entries that changed
// since the last time (servers resend unchanged metadata often).
func (p *Player) sendEntityData(e *entity, full bool) {
	s := &p.ents.scratch
	s.Reset()
	var t dataTable
	p.writeEntityData(dataWriter{s, &t, p.ver(), p.sentType(e.id)}, e)
	var starts, ends [32]uint16
	var changed uint64
	for i := 0; i < t.n; i++ {
		idx, st, en := t.index[i], t.start[i], uint16(len(s.B))
		if i+1 < t.n {
			en = t.start[i+1]
		}
		if idx >= 32 {
			changed |= 1 << i
			continue
		}
		starts[idx], ends[idx] = st, en
		if full || e.dataEnd[idx] == 0 || !bytes.Equal(e.data0[e.dataStart[idx]:e.dataEnd[idx]], s.B[st:en]) {
			changed |= 1 << i
		}
	}
	e.data0 = append(e.data0[:0], s.B...)
	e.dataStart, e.dataEnd = starts, ends
	if changed == 0 {
		return
	}
	w := p.pk()
	w.VarInt(e.id)
	for i := 0; i < t.n; i++ {
		if changed&(1<<i) == 0 {
			continue
		}
		en := uint16(len(s.B))
		if i+1 < t.n {
			en = t.start[i+1]
		}
		w.Raw(s.B[t.start[i]:en])
	}
	w.Byte(0xff)
	p.send(latest.ClientboundPlaySetEntityData, w)
}

// writeEntityData writes e's entity data entries.
func (p *Player) writeEntityData(d dataWriter, e *entity) {
	m := e.meta
	bit := func(flag int, b byte) byte {
		if e.flag(flag) {
			return b
		}
		return 0
	}
	kind := e.t.kind
	if kind&entText != 0 {
		p.writeTextData(d, e)
		return
	}

	// Entity.
	hidden := bit(protocol.EntityDataFlagInvisible, 0x20)
	if s, ok := m[protocol.EntityDataKeyScale].(float32); ok && s == 0 && e.bedrock == "minecraft:armor_stand" {
		hidden = 0x20 // drawn at size 0: a marker that only carries a text
	}
	d.byteVal(edSharedFlags, bit(protocol.EntityDataFlagOnFire, 0x01)|bit(protocol.EntityDataFlagSneaking, 0x02)|
		bit(protocol.EntityDataFlagSprinting, 0x08)|bit(protocol.EntityDataFlagSwimming, 0x10)|
		hidden|bit(protocol.EntityDataFlagGliding, 0x80))
	if v, ok := m[protocol.EntityDataKeyAirSupply].(int16); ok && e.living() {
		d.intVal(edAirSupply, int32(v))
	}
	if kind&entPlayer == 0 {
		name := shownName(e, m) // npc.go: NPCs show their raw-text name
		d.head(edCustomName)
		d.w.Bool(name != "")
		if name != "" {
			c := text.Legacy(name, text.Bedrock)
			c.Write(d.w)
		}
		always := e.flag(protocol.EntityDataFlagAlwaysShowName) || metaInt(m, protocol.EntityDataKeyAlwaysShowNameTag) != 0
		// A tag of several lines is a text display instead (mobTag): Java's is one line.
		d.boolVal(edCustomNameVisible, name != "" && always && !multiLineTag(name))
	}
	d.boolVal(edSilent, e.flag(protocol.EntityDataFlagSilent))
	if kind&(entProjectile) != 0 && e.flags != 0 {
		d.boolVal(edNoGravity, !e.flag(protocol.EntityDataFlagHasGravity))
	}
	pose := int32(poseStanding)
	switch {
	case e.flag(protocol.EntityDataFlagSleeping):
		pose = poseSleeping
	case e.flag(protocol.EntityDataFlagGliding):
		pose = poseFallFlying
	case e.flag(protocol.EntityDataFlagSwimming) && kind&entPlayer != 0:
		pose = poseSwimming
	case e.flag(protocol.EntityDataFlagSneaking) && kind&entPlayer != 0:
		pose = poseCrouching
	case e.bedrock == "minecraft:warden" && e.flag(protocol.EntityDataFlagEmerging):
		pose = poseEmerging
	case e.bedrock == "minecraft:warden" && e.flag(protocol.EntityDataFlagDigging):
		pose = poseDigging
	case e.bedrock == "minecraft:warden" && e.flag(protocol.EntityDataFlagRoaring):
		pose = poseRoaring
	case e.bedrock == "minecraft:warden" && e.flag(protocol.EntityDataFlagSniffing):
		pose = poseSniffing
	}
	d.varVal(edPose, pose)
	if f := metaFloat(m, protocol.EntityDataKeyFreezingEffectStrength); f > 0 && e.living() {
		d.intVal(edTicksFrozen, int32(f*140))
	}

	if e.living() {
		d.byteVal(edLivingFlags, bit(protocol.EntityDataFlagUsingItem, 0x01))
		if e.hasHealth {
			h := e.health
			if e.dead {
				h = 0
			}
			d.floatVal(edHealth, h)
		}
		p.writeEffectData(d, e)
		bp, ok := m[protocol.EntityDataKeyBedPosition].(protocol.BlockPos)
		sleeping := ok && e.flag(protocol.EntityDataFlagSleeping)
		if d.head(edSleepingPos) {
			d.w.Bool(sleeping)
			if sleeping {
				d.w.Position(int(bp[0]), int(bp[1]), int(bp[2]))
			}
		}
	}
	if kind&entMob != 0 {
		target, _ := m[protocol.EntityDataKeyTarget].(int64)
		d.byteVal(edMobFlags, bit(protocol.EntityDataFlagNoAI, 0x01)|bit(protocol.EntityDataFlagAngry, 0x04)|aggressive(target))
	}
	baby := e.flag(protocol.EntityDataFlagBaby)
	switch {
	case e.java == "minecraft:zoglin": // a Monster with a baby field of its own, not a Zombie
		d.boolVal(edZoglinBaby, baby)
	case kind&entZombieBaby != 0:
		d.boolVal(edZombieBaby, baby)
	case kind&entAgeable != 0:
		d.boolVal(edAgeableBaby, baby)
	}
	if kind&entPiglinBaby != 0 {
		d.boolVal(edPiglinBaby, baby)
	}
	switch {
	case kind&entPlayer != 0:
		d.byteVal(edPlayerSkinParts, 0x7f) // skin layers
	case e.bedrock == "minecraft:armor_stand":
		d.byteVal(edArmourStandFlags, 0x04) // arms: Bedrock stands always have them
		pose := armourStandPoses[0]
		if i := metaInt(m, protocol.EntityDataKeyPoseIndex); i >= 0 && int(i) < len(armourStandPoses) {
			pose = armourStandPoses[i]
		}
		for i, r := range pose {
			if d.head(edArmourStandPoses[i]) {
				d.w.Float32(r[0])
				d.w.Float32(r[1])
				d.w.Float32(r[2])
			}
		}
	case e.bedrock == "minecraft:item":
		var js jitem.Stack
		if p.javaItem(e.item, &js) && d.head(edItemEntityItem) {
			js.EncodeFor(d.w, jitem.For(p.ver()))
		}
	case e.bedrock == "minecraft:fireworks_rocket":
		// An elytra rocket: the Java rocket boosts the gliding entity it is attached to (data 9,
		// optional entity id) every tick until it goes, the same push BDS gives the shooter. Not
		// attached, the Java client did not boost at all and only BDS corrections pulled it along.
		if id, ok := p.fireworkAttached(m); ok {
			d.varVal(edFireworkAttached, id+1)
		}
	case e.bedrock == "minecraft:xp_orb":
		d.intVal(edXPValue, max(1, metaInt(m, protocol.EntityDataKeyValue)))
	case e.bedrock == "minecraft:tnt":
		d.intVal(edTNTFuse, max(0, metaInt(m, protocol.EntityDataKeyFuseTime)))
	case kind&entArrow != 0:
		d.byteVal(edArrowFlags, bit(protocol.EntityDataFlagCritical, 0x01))
		if e.bedrock == "minecraft:thrown_trident" {
			d.boolVal(edTridentFoil, e.flag(protocol.EntityDataFlagEnchanted))
		}
	case e.bedrock == "minecraft:painting":
		d.varVal(edHangingDirection, e.data)
		if id := p.ver().RegistryID("minecraft:painting_variant", "minecraft:"+e.painting); id >= 0 {
			d.varVal(edPaintingVariant, id+1)
		}
	case e.bedrock == "minecraft:frame":
		d.varVal(edHangingDirection, e.data)
		var js jitem.Stack
		if !d.head(edFrameItem) {
			break
		}
		if frameItem(e.frameNBT, &js) {
			if it, ok := e.frameNBT["Item"].(map[string]any); ok {
				// A custom item: paper with the converted pack's model and name, as in inventories.
				if name, _ := it["Name"].(string); name != "" && !strings.HasPrefix(name, "minecraft:") {
					js.ID = javaPaper
					p.packItem(name, &js)
				}
				if tag, ok := it["tag"].(map[string]any); ok {
					p.mapItem(tag, &js)
				}
			}
			js.EncodeFor(d.w, jitem.For(p.ver()))
		} else {
			jitem.WriteEmpty(d.w)
		}
		d.intVal(edFrameRotation, frameRotation(e.frameNBT))
	case e.bedrock == "minecraft:cushion" && e.java == "minecraft:cushion":
		d.varVal(edCushionColour, cushionColour(e))
	case e.bedrock == "minecraft:cushion":
		d.floatVal(edInteractionWidth, 1)
		d.floatVal(edInteractionHeight, cushionHeight)
		d.boolVal(edInteractionRespond, true)
	case e.bedrock == "minecraft:wither_skull_dangerous":
		d.boolVal(edWitherSkullDanger, true)
	case e.bedrock == "minecraft:egg":
		p.writePropData(d, e)
	case kind&entMob != 0:
		p.writeMobData(d, e)
		p.writePropData(d, e)
	}
}

// aggressive is the Mob flag of a mob with an attack target (raised arms, drawn weapons).
func aggressive(target int64) byte {
	if target != 0 && target != -1 {
		return 0x04
	}
	return 0
}

// writeMobData writes the type-specific data of a mob (v1's mobdata.go).
func (p *Player) writeMobData(d dataWriter, e *entity) {
	m := e.meta
	bit := func(flag int, b byte) byte {
		if e.flag(flag) {
			return b
		}
		return 0
	}
	variant := metaInt(m, protocol.EntityDataKeyVariant)
	mark := metaInt(m, protocol.EntityDataKeyMarkVariant)
	colour := metaInt(m, protocol.EntityDataKeyColorIndex)
	tame := bit(protocol.EntityDataFlagSitting, 0x01) | bit(protocol.EntityDataFlagTamed, 0x04)
	switch e.bedrock {
	case "minecraft:horse", "minecraft:donkey", "minecraft:mule", "minecraft:llama", "minecraft:trader_llama",
		"minecraft:skeleton_horse", "minecraft:zombie_horse", "minecraft:camel", "minecraft:camel_husk":
		d.byteVal(edHorseFlags, bit(protocol.EntityDataFlagTamed, 0x02)|bit(protocol.EntityDataFlagEating, 0x10)|bit(protocol.EntityDataFlagStanding, 0x20))
		switch e.bedrock {
		case "minecraft:horse":
			d.intVal(edHorseVariant, variant&0xff|(mark&0xff)<<8)
		case "minecraft:donkey", "minecraft:mule":
			d.boolVal(edChested, e.flag(protocol.EntityDataFlagChested))
		case "minecraft:llama", "minecraft:trader_llama":
			d.boolVal(edChested, e.flag(protocol.EntityDataFlagChested))
			d.intVal(edLlamaStrength, max(1, min(5, metaInt(m, protocol.EntityDataKeyStrength))))
			d.intVal(edLlamaVariant, max(0, min(3, variant)))
		}
	case "minecraft:sheep":
		d.byteVal(edSheepWool, byte(colour&0x0f)|bit(protocol.EntityDataFlagSheared, 0x10))
	case "minecraft:cat":
		d.byteVal(edTameFlags, tame)
		if variant >= 0 && int(variant) < len(catVariants) {
			d.varVal(edCatVariant, catVariants[variant])
		}
		d.boolVal(edCatLying, e.flag(protocol.EntityDataFlagResting))
		if e.flag(protocol.EntityDataFlagTamed) {
			d.intVal(edCatCollar, colour&0x0f)
		}
	case "minecraft:wolf":
		d.byteVal(edTameFlags, tame)
		d.boolVal(edWolfInterested, e.flag(protocol.EntityDataFlagInterested))
		if e.flag(protocol.EntityDataFlagTamed) {
			d.intVal(edWolfCollar, colour&0x0f)
		}
		if variant >= 0 && int(variant) < len(wolfVariants) {
			d.varVal(edWolfVariant, wolfVariants[variant])
		}
	case "minecraft:parrot":
		d.byteVal(edTameFlags, tame)
		d.intVal(edParrotVariant, max(0, min(4, variant)))
	case "minecraft:frog":
		if variant >= 0 && int(variant) < len(frogVariants) {
			d.varVal(edFrogVariant, frogVariants[variant])
		}
	case "minecraft:villager_v2", "minecraft:villager", "minecraft:npc", "minecraft:zombie_villager_v2", "minecraft:zombie_villager":
		data := edVillagerData
		if e.bedrock == "minecraft:zombie_villager_v2" || e.bedrock == "minecraft:zombie_villager" {
			data = edZVillagerData
			d.boolVal(edZVillagerConverting, e.flag(protocol.EntityDataFlagConverting))
		}
		typ, prof := int32(2), int32(0)
		if e.bedrock == "minecraft:villager_v2" || e.bedrock == "minecraft:zombie_villager_v2" {
			if mark >= 0 && int(mark) < len(villagerType) {
				typ = villagerType[mark]
			}
			if variant >= 0 && int(variant) < len(villagerProfession) {
				prof = villagerProfession[variant]
			}
		}
		if d.head(data) {
			d.w.VarInt(typ)
			d.w.VarInt(prof)
			d.w.VarInt(max(1, metaInt(m, protocol.EntityDataKeyTradeTier)+1))
		}
	case "minecraft:fox":
		d.intVal(edFoxType, max(0, min(1, variant)))
		d.byteVal(edFoxFlags, bit(protocol.EntityDataFlagSitting, 0x01)|bit(protocol.EntityDataFlagSneaking, 0x04)|
			bit(protocol.EntityDataFlagInterested, 0x08)|bit(protocol.EntityDataFlagSleeping, 0x20))
	case "minecraft:rabbit":
		d.intVal(edRabbitType, max(0, min(5, variant)))
	case "minecraft:mooshroom":
		d.intVal(edMooshroomType, max(0, min(1, variant)))
	case "minecraft:axolotl":
		v := max(0, min(4, variant))
		if v == 1 || v == 3 {
			v = 4 - v // Bedrock 1 cyan / 3 wild, Java 1 wild / 3 cyan
		}
		d.intVal(edAxolotlVariant, v)
		d.boolVal(edAxolotlPlayingDead, e.flag(protocol.EntityDataFlagPlayingDead))
	case "minecraft:tropicalfish":
		d.intVal(edTropicalVariant, variant&0xff|(mark&0xff)<<8|(colour&0xff)<<16|(metaInt(m, protocol.EntityDataKeyColorTwoIndex)&0xff)<<24)
	case "minecraft:pufferfish":
		d.intVal(edPuffState, max(0, min(2, metaInt(m, protocol.EntityDataKeyPuffedState))))
	case "minecraft:slime", "minecraft:magma_cube":
		size := int32(math.Round(float64(metaFloat(m, protocol.EntityDataKeyWidth)) / 0.52))
		d.intVal(edSlimeSize, max(1, size))
	case "minecraft:goat":
		horns := metaInt(m, protocol.EntityDataKeyGoatHornCount)
		d.boolVal(edGoatLeftHorn, horns >= 1)
		d.boolVal(edGoatRightHorn, horns >= 2)
	case "minecraft:creeper":
		swell := int32(-1)
		if e.flag(protocol.EntityDataFlagIgnited) || metaInt(m, protocol.EntityDataKeySwell) > 0 {
			swell = 1
		}
		d.intVal(edCreeperSwell, swell)
		d.boolVal(edCreeperPowered, e.flag(protocol.EntityDataFlagPowered))
		d.boolVal(edCreeperIgnited, e.flag(protocol.EntityDataFlagIgnited))
	case "minecraft:enderman":
		state := int32(0)
		if rid := metaInt(m, protocol.EntityDataKeyCarryBlockRuntimeID); rid != 0 {
			state = p.ver().BlockState(p.blockState(uint32(rid)))
		}
		d.varVal(edEndermanCarry, state)
		d.boolVal(edEndermanStaredAt, e.flag(protocol.EntityDataFlagAngry))
	case "minecraft:bat":
		d.byteVal(edBatFlags, bit(protocol.EntityDataFlagResting, 0x01))
	case "minecraft:spider", "minecraft:cave_spider":
		d.byteVal(edSpiderFlags, bit(protocol.EntityDataFlagWallClimbing, 0x01))
	case "minecraft:blaze":
		d.byteVal(edBlazeFlags, bit(protocol.EntityDataFlagOnFire, 0x01)|bit(protocol.EntityDataFlagCharged, 0x01))
	case "minecraft:snow_golem":
		d.byteVal(edSnowGolemPumpkin, 0x10&^bit(protocol.EntityDataFlagSheared, 0x10))
	case "minecraft:polar_bear":
		d.boolVal(edPolarBearStanding, e.flag(protocol.EntityDataFlagStanding))
	case "minecraft:turtle":
		d.boolVal(edTurtleHasEgg, e.flag(protocol.EntityDataFlagPregnant))
		d.boolVal(edTurtleLayingEgg, e.flag(protocol.EntityDataFlagLayingEgg))
	case "minecraft:ghast":
		d.boolVal(edGhastCharging, metaInt(m, protocol.EntityDataKeyChargeAmount) > 0)
	case "minecraft:pillager":
		d.boolVal(edRaiderCelebrating, e.flag(protocol.EntityDataFlagCelebrating))
		d.boolVal(edPillagerCharging, e.flag(protocol.EntityDataFlagCharging))
	case "minecraft:vindicator", "minecraft:ravager", "minecraft:evocation_illager":
		d.boolVal(edRaiderCelebrating, e.flag(protocol.EntityDataFlagCelebrating))
	case "minecraft:witch":
		d.boolVal(edRaiderCelebrating, e.flag(protocol.EntityDataFlagCelebrating))
		d.boolVal(edWitchUsingItem, e.flag(protocol.EntityDataFlagUsingItem))
	case "minecraft:vex":
		d.byteVal(edVexFlags, bit(protocol.EntityDataFlagCharging, 0x01))
	case "minecraft:piglin":
		d.boolVal(edPiglinCharging, e.flag(protocol.EntityDataFlagCharging))
		d.boolVal(edPiglinDancing, e.flag(protocol.EntityDataFlagDancing))
	}
}

// itemName is the name of a server item network id.
func (p *Player) itemName(id int32) string {
	if p.rem == nil {
		return ""
	}
	if p.ents.itemNames == nil {
		p.ents.itemNames = make(map[int32]string, len(p.rem.gd.Items))
		for _, it := range p.rem.gd.Items {
			p.ents.itemNames[int32(it.RuntimeID)] = it.Name
		}
	}
	return p.ents.itemNames[id]
}

// javaItem converts a Bedrock item stack: the Java item, count, enchantment glint and leather
// colour (what an entity shows). It reports false for an empty or unknown stack.
func (p *Player) javaItem(st protocol.ItemStack, js *jitem.Stack) bool {
	if javaItemHook != nil {
		return javaItemHook(p, st, js)
	}
	js.Reset()
	if st.NetworkID == 0 || st.Count == 0 {
		return false
	}
	name := p.itemName(st.NetworkID)
	if name == "" {
		return false
	}
	id, _ := javamap.ItemID(name, int16(st.MetadataValue))
	js.ID, js.Count = id, int32(max(1, min(99, st.Count)))
	if nbt := st.NBTData; nbt != nil {
		if _, ok := nbt["ench"]; ok {
			js.EnchantmentGlintOverride = true
			js.Add(jitem.CompEnchantmentGlintOverride)
		}
		if c, ok := nbt["customColor"].(int32); ok {
			js.DyedColor = c & 0xffffff
			js.Add(jitem.CompDyedColor)
		}
	}
	return true
}

// sameStack reports whether two stacks look the same (item, count, data, no NBT both or the
// same NBT size).
func sameStack(a, b protocol.ItemStack) bool {
	if a.NetworkID == 0 && b.NetworkID == 0 {
		return true
	}
	return a.NetworkID == b.NetworkID && a.MetadataValue == b.MetadataValue && a.Count == b.Count &&
		a.BlockRuntimeID == b.BlockRuntimeID && len(a.NBTData) == len(b.NBTData)
}

// writeItem writes an item stack (the empty stack if it converts to none).
func (p *Player) writeItem(w *wire.Writer, st protocol.ItemStack) {
	var js jitem.Stack
	if !p.javaItem(st, &js) {
		jitem.WriteEmpty(w)
		return
	}
	js.EncodeFor(w, jitem.For(p.ver()))
}

// sendEquipment sends what a living entity holds and wears.
func (p *Player) sendEquipment(e *entity) {
	w := p.pk()
	w.VarInt(e.id)
	for slot := range e.equip {
		b := byte(slot)
		if slot < len(e.equip)-1 {
			b |= 0x80
		}
		w.Byte(b)
		if slot == slotMainHand && e.equip[slot].NetworkID == 0 && propHeldItem(p, w, e) {
			continue
		}
		p.writeItem(w, e.equip[slot])
	}
	p.send(latest.ClientboundPlaySetEquipment, w)
	p.sendSaddle(e)
}

// saddleable are the Bedrock mobs whose saddle is a flag.
var saddleable = map[string]bool{
	"minecraft:pig": true, "minecraft:strider": true, "minecraft:horse": true, "minecraft:donkey": true,
	"minecraft:mule": true, "minecraft:camel": true, "minecraft:camel_husk": true, "minecraft:skeleton_horse": true,
	"minecraft:zombie_horse": true, "minecraft:nautilus": true, "minecraft:zombie_nautilus": true,
}

// sendSaddle shows a saddle (the Bedrock saddled flag) in the Java saddle slot.
func (p *Player) sendSaddle(e *entity) {
	if !saddleable[e.bedrock] {
		return
	}
	saddled := int8(0)
	if e.flag(protocol.EntityDataFlagSaddled) {
		saddled = 1
	}
	if saddled == e.saddle {
		return
	}
	e.saddle = saddled
	w := p.pk()
	w.VarInt(e.id)
	w.Byte(slotSaddle)
	if e.flag(protocol.EntityDataFlagSaddled) {
		var js jitem.Stack
		js.ID, js.Count = latest.BuiltinID("minecraft:item", "minecraft:saddle"), 1
		js.EncodeFor(w, jitem.For(p.ver()))
	} else {
		jitem.WriteEmpty(w)
	}
	p.send(latest.ClientboundPlaySetEquipment, w)
}

// fireworkAttached is the Java id of the gliding player a rocket was fired by (its shooter, when
// that player glides): the entity it boosts.
func (p *Player) fireworkAttached(m protocol.EntityMetadata) (int32, bool) {
	shooter, ok := m[protocol.EntityDataKeyFireworkShooterID].(int64)
	if !ok || shooter == 0 || shooter == -1 {
		return 0, false
	}
	glide := int64(1) << protocol.EntityDataFlagGliding
	if shooter == p.rem.gd.EntityUniqueID {
		return SelfEntityID, p.mv.gliding || p.self.bflags&glide != 0
	}
	r, ok := p.ents.RuntimeOf(shooter)
	if !ok {
		return 0, false
	}
	o, ok := p.ents.shown[r]
	if !ok || o.flags&glide == 0 {
		return 0, false
	}
	return p.ents.JavaID(r), true
}
