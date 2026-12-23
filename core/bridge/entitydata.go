package bridge

import (
	"fmt"
	"sync"

	v778 "github.com/ezchr/go-mcjava/v778"
	"github.com/ezchr/go-mcjava/version"
	"github.com/ezchr/go-mcjava/wire"
)

// Entity data fields (set_entity_data) by the class that declares them and their name in it.
// Their indexes and serializers are looked up for each client version (go-mcjava's tables from the
// server classes): they move between versions (26.4 gave Zombie a field at 19 and moved the
// ZombieVillager ones up by one), so no index is written as a bare number.
type edField struct{ class, field string }

var (
	edSharedFlags       = edField{"Entity", "DATA_SHARED_FLAGS_ID"}
	edAirSupply         = edField{"Entity", "DATA_AIR_SUPPLY_ID"}
	edCustomName        = edField{"Entity", "DATA_CUSTOM_NAME"}
	edCustomNameVisible = edField{"Entity", "DATA_CUSTOM_NAME_VISIBLE"}
	edSilent            = edField{"Entity", "DATA_SILENT"}
	edNoGravity         = edField{"Entity", "DATA_NO_GRAVITY"}
	edPose              = edField{"Entity", "DATA_POSE"}
	edTicksFrozen       = edField{"Entity", "DATA_TICKS_FROZEN"}

	edLivingFlags     = edField{"LivingEntity", "DATA_LIVING_ENTITY_FLAGS"}
	edHealth          = edField{"LivingEntity", "DATA_HEALTH_ID"}
	edEffectParticles = edField{"LivingEntity", "DATA_EFFECT_PARTICLES"}
	edEffectAmbience  = edField{"LivingEntity", "DATA_EFFECT_AMBIENCE_ID"}
	edSleepingPos     = edField{"LivingEntity", "SLEEPING_POS_ID"}
	edMobFlags        = edField{"Mob", "DATA_MOB_FLAGS_ID"}
	edAgeableBaby     = edField{"AgeableMob", "DATA_BABY_ID"}
	edZombieBaby      = edField{"Zombie", "DATA_BABY_ID"}
	edPiglinBaby      = edField{"Piglin", "DATA_BABY_ID"}
	edZoglinBaby      = edField{"Zoglin", "DATA_BABY_ID"}
	edPlayerSkinParts = edField{"Avatar", "DATA_PLAYER_MODE_CUSTOMISATION"}
	edAbsorption      = edField{"Player", "DATA_PLAYER_ABSORPTION_ID"}

	edArmourStandFlags = edField{"ArmorStand", "DATA_CLIENT_FLAGS"}
	edArmourStandPoses = [6]edField{{"ArmorStand", "DATA_HEAD_POSE"}, {"ArmorStand", "DATA_BODY_POSE"},
		{"ArmorStand", "DATA_LEFT_ARM_POSE"}, {"ArmorStand", "DATA_RIGHT_ARM_POSE"},
		{"ArmorStand", "DATA_LEFT_LEG_POSE"}, {"ArmorStand", "DATA_RIGHT_LEG_POSE"}}
	edItemEntityItem      = edField{"ItemEntity", "DATA_ITEM"}
	edFireworkAttached    = edField{"FireworkRocketEntity", "DATA_ATTACHED_TO_TARGET"}
	edXPValue             = edField{"ExperienceOrb", "DATA_VALUE"}
	edTNTFuse             = edField{"PrimedTnt", "DATA_FUSE_ID"}
	edArrowFlags          = edField{"AbstractArrow", "ID_FLAGS"}
	edTridentFoil         = edField{"ThrownTrident", "ID_FOIL"}
	edHangingDirection    = edField{"HangingEntity", "DATA_DIRECTION"}
	edPaintingVariant     = edField{"Painting", "DATA_PAINTING_VARIANT_ID"}
	edFrameItem           = edField{"ItemFrame", "DATA_ITEM"}
	edFrameRotation       = edField{"ItemFrame", "DATA_ROTATION"}
	edWitherSkullDanger   = edField{"WitherSkull", "DATA_DANGEROUS"}
	edThrownItem          = edField{"ThrowableItemProjectile", "DATA_ITEM_STACK"}
	edHorseFlags          = edField{"AbstractHorse", "DATA_ID_FLAGS"}
	edHorseVariant        = edField{"Horse", "DATA_ID_TYPE_VARIANT"}
	edChested             = edField{"AbstractChestedHorse", "DATA_ID_CHEST"}
	edLlamaStrength       = edField{"Llama", "DATA_STRENGTH_ID"}
	edLlamaVariant        = edField{"Llama", "DATA_VARIANT_ID"}
	edCushionColour       = edField{"Cushion", "DATA_COLOR"}
	edSheepWool           = edField{"Sheep", "DATA_WOOL_ID"}
	edTameFlags           = edField{"TamableAnimal", "DATA_FLAGS_ID"}
	edCatVariant          = edField{"Cat", "DATA_VARIANT_ID"}
	edCatLying            = edField{"Cat", "IS_LYING"}
	edCatCollar           = edField{"Cat", "DATA_COLLAR_COLOR"}
	edCatSound            = edField{"Cat", "DATA_SOUND_VARIANT_ID"}
	edWolfInterested      = edField{"Wolf", "DATA_INTERESTED_ID"}
	edWolfCollar          = edField{"Wolf", "DATA_COLLAR_COLOR"}
	edWolfVariant         = edField{"Wolf", "DATA_VARIANT_ID"}
	edWolfSound           = edField{"Wolf", "DATA_SOUND_VARIANT_ID"}
	edParrotVariant       = edField{"Parrot", "DATA_VARIANT_ID"}
	edFrogVariant         = edField{"Frog", "DATA_VARIANT_ID"}
	edVillagerData        = edField{"Villager", "DATA_VILLAGER_DATA"}
	edZVillagerConverting = edField{"ZombieVillager", "DATA_CONVERTING_ID"}
	edZVillagerData       = edField{"ZombieVillager", "DATA_VILLAGER_DATA"}
	edFoxType             = edField{"Fox", "DATA_TYPE_ID"}
	edFoxFlags            = edField{"Fox", "DATA_FLAGS_ID"}
	edRabbitType          = edField{"Rabbit", "DATA_TYPE_ID"}
	edMooshroomType       = edField{"MushroomCow", "DATA_TYPE"}
	edAxolotlVariant      = edField{"Axolotl", "DATA_VARIANT"}
	edAxolotlPlayingDead  = edField{"Axolotl", "DATA_PLAYING_DEAD"}
	edTropicalVariant     = edField{"TropicalFish", "DATA_ID_TYPE_VARIANT"}
	edPuffState           = edField{"Pufferfish", "PUFF_STATE"}
	edSlimeSize           = edField{"AbstractCubeMob", "ID_SIZE"}
	edGoatLeftHorn        = edField{"Goat", "DATA_HAS_LEFT_HORN"}
	edGoatRightHorn       = edField{"Goat", "DATA_HAS_RIGHT_HORN"}
	edCreeperSwell        = edField{"Creeper", "DATA_SWELL_DIR"}
	edCreeperPowered      = edField{"Creeper", "DATA_IS_POWERED"}
	edCreeperIgnited      = edField{"Creeper", "DATA_IS_IGNITED"}
	edEndermanCarry       = edField{"EnderMan", "DATA_CARRY_STATE"}
	edEndermanStaredAt    = edField{"EnderMan", "DATA_STARED_AT"}
	edBatFlags            = edField{"Bat", "DATA_ID_FLAGS"}
	edSpiderFlags         = edField{"Spider", "DATA_FLAGS_ID"}
	edBlazeFlags          = edField{"Blaze", "DATA_FLAGS_ID"}
	edSnowGolemPumpkin    = edField{"SnowGolem", "DATA_PUMPKIN_ID"}
	edPolarBearStanding   = edField{"PolarBear", "DATA_STANDING_ID"}
	edTurtleHasEgg        = edField{"Turtle", "HAS_EGG"}
	edTurtleLayingEgg     = edField{"Turtle", "LAYING_EGG"}
	edGhastCharging       = edField{"Ghast", "DATA_IS_CHARGING"}
	edRaiderCelebrating   = edField{"Raider", "IS_CELEBRATING"}
	edPillagerCharging    = edField{"Pillager", "IS_CHARGING_CROSSBOW"}
	edWitchUsingItem      = edField{"Witch", "DATA_USING_ITEM"}
	edVexFlags            = edField{"Vex", "DATA_FLAGS_ID"}
	edPiglinCharging      = edField{"Piglin", "DATA_IS_CHARGING_CROSSBOW"}
	edPiglinDancing       = edField{"Piglin", "DATA_IS_DANCING"}
	edSalmonType          = edField{"Salmon", "DATA_TYPE"}
	edCowVariant          = edField{"Cow", "DATA_VARIANT_ID"}
	edCowSound            = edField{"Cow", "DATA_SOUND_VARIANT_ID"}
	edPigVariant          = edField{"Pig", "DATA_VARIANT_ID"}
	edPigSound            = edField{"Pig", "DATA_SOUND_VARIANT_ID"}
	edChickenVariant      = edField{"Chicken", "DATA_VARIANT_ID"}
	edChickenSound        = edField{"Chicken", "DATA_SOUND_VARIANT_ID"}
	edNautilusVariant     = edField{"ZombieNautilus", "DATA_VARIANT_ID"}
	edArmadilloState      = edField{"Armadillo", "ARMADILLO_STATE"}
	edCreakingCanMove     = edField{"Creaking", "CAN_MOVE"}
	edCreakingActive      = edField{"Creaking", "IS_ACTIVE"}
	edCreakingTearing     = edField{"Creaking", "IS_TEARING_DOWN"}
	edBeeFlags            = edField{"Bee", "DATA_FLAGS_ID"}
	edCopperWeather       = edField{"CopperGolem", "DATA_WEATHER_STATE"}
	edCopperGolemState    = edField{"CopperGolem", "COPPER_GOLEM_STATE"}
	edHappyGhastStill     = edField{"HappyGhast", "STAYS_STILL"}

	edDisplayInterpDelay    = edField{"Display", "DATA_TRANSFORMATION_INTERPOLATION_START_DELTA_TICKS_ID"}
	edDisplayInterpDuration = edField{"Display", "DATA_TRANSFORMATION_INTERPOLATION_DURATION_ID"}
	edDisplayPosInterp      = edField{"Display", "DATA_POS_ROT_INTERPOLATION_DURATION_ID"}
	edDisplayTranslation    = edField{"Display", "DATA_TRANSLATION_ID"}
	edDisplayScale          = edField{"Display", "DATA_SCALE_ID"}
	edDisplayLeftRotation   = edField{"Display", "DATA_LEFT_ROTATION_ID"}
	edDisplayBillboard      = edField{"Display", "DATA_BILLBOARD_RENDER_CONSTRAINTS_ID"}
	edDisplayBrightness     = edField{"Display", "DATA_BRIGHTNESS_OVERRIDE_ID"}
	edItemDisplayItem       = edField{"ItemDisplay", "DATA_ITEM_STACK_ID"}
	edTextDisplayText       = edField{"TextDisplay", "DATA_TEXT_ID"}
	edTextDisplayStyle      = edField{"TextDisplay", "DATA_STYLE_FLAGS_ID"}
	edBlockDisplayState     = edField{"BlockDisplay", "DATA_BLOCK_STATE_ID"}
	edInteractionWidth      = edField{"Interaction", "DATA_WIDTH_ID"}
	edInteractionHeight     = edField{"Interaction", "DATA_HEIGHT_ID"}
	edInteractionRespond    = edField{"Interaction", "DATA_RESPONSE_ID"}
	edMannequinProfile      = edField{"Mannequin", "DATA_PROFILE"}
	edMannequinDescription  = edField{"Mannequin", "DATA_DESCRIPTION"}
)

// edStrict makes a refused field panic (the tests); a server skips it (logged at debug), which
// keeps the client connected: data of a class the entity is not drops it ("Invalid entity data
// item type").
var edStrict bool

// lookupField is f's index and serializer for an entity of Java type typ ("minecraft:slime"; ""
// unknown) in client version v (nil: the newest). ok is false when v has no f, or typ is known and
// f's class is not one of typ's classes in v.
func lookupField(v *version.Version, typ string, f edField) (index byte, ser int32, ok bool) {
	if v == nil {
		v = version.Newest
	}
	if typ == "" {
		return v.EntityDataField(f.class, f.field)
	}
	index, ser, ok = v.EntityDataFieldFor(typ, f.class, f.field)
	if !ok && v.EntityTypeClasses(typ) != nil {
		if edStrict {
			panic(fmt.Sprintf("bridge: entity data %s.%s refused for %s in %s (classes %v)", f.class, f.field, typ, v.Name, v.EntityTypeClasses(typ)))
		}
		cfg.Log.Debug("entity data field not of the entity's classes; skipped", "class", f.class, "field", f.field, "type", typ, "version", v.Name)
	}
	return index, ser, ok
}

// dataHead writes the head of an entity data entry, the field's index and serializer in the
// client version v, for an entity of Java type typ ("" unknown). false (nothing written): the
// type has no such field for v, and the caller writes no value either.
func dataHead(w *wire.Writer, v *version.Version, typ string, f edField) bool {
	i, s, ok := lookupField(v, typ, f)
	if !ok {
		return false
	}
	w.Byte(i)
	w.VarInt(s)
	return true
}

// dataHead writes the head of an entry of the set_entity_data body w, whose entity id it starts
// with: checked against the Java type this client was sent for that entity.
func (p *Player) dataHead(w *wire.Writer, f edField) bool {
	return dataHead(w, p.ver(), p.sentTypeOf(w.B), f)
}

// javaTypeNames maps a version's entity_type ids to their names.
var javaTypeNames sync.Map // *version.Version -> map[int32]string

func javaTypeName(v *version.Version, id int32) string {
	if m, ok := javaTypeNames.Load(v); ok {
		return m.(map[int32]string)[id]
	}
	m := map[int32]string{}
	for name := range v778.Builtin["minecraft:entity_type"] {
		if i := v.BuiltinID("minecraft:entity_type", name); i >= 0 {
			m[i] = name
		}
	}
	javaTypeNames.Store(v, m)
	return m[id]
}

// noteSent records the Java type of the entity an add_entity body (id, UUID, type) tells the
// client of, so that its entity data is checked against that type (a stand-in's, not the actor's).
func (c *JavaConn) noteSent(b []byte) {
	r := wire.NewReader(b)
	eid := r.VarInt()
	r.UUID()
	typ := r.VarInt()
	if r.Err != nil || c.ver == nil {
		return
	}
	name := javaTypeName(c.ver, typ)
	c.sentMu.Lock()
	if c.sentTypes == nil {
		c.sentTypes = map[int32]string{}
	}
	c.sentTypes[eid] = name
	c.sentMu.Unlock()
}

// sentType is the Java type this client was sent for entity id ("" unknown).
func (p *Player) sentType(id int32) string {
	if id == SelfEntityID {
		return "minecraft:player"
	}
	c := p.java
	c.sentMu.Lock()
	defer c.sentMu.Unlock()
	return c.sentTypes[id]
}

// sentTypeOf is the Java type sent for the entity whose id body starts with ("" unknown).
func (p *Player) sentTypeOf(body []byte) string {
	r := wire.NewReader(body)
	id := r.VarInt()
	if r.Err != nil {
		return ""
	}
	return p.sentType(id)
}

// writeIntData writes an int entity data entry.
func (p *Player) writeIntData(w *wire.Writer, f edField, val int32) {
	if p.dataHead(w, f) {
		w.VarInt(val)
	}
}
