package bridge

import (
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
	edInteractionWidth      = edField{"Interaction", "DATA_WIDTH_ID"}
	edInteractionHeight     = edField{"Interaction", "DATA_HEIGHT_ID"}
	edInteractionRespond    = edField{"Interaction", "DATA_RESPONSE_ID"}
	edMannequinProfile      = edField{"Mannequin", "DATA_PROFILE"}
	edMannequinDescription  = edField{"Mannequin", "DATA_DESCRIPTION"}
)

// dataHead writes the head of an entity data entry, the field's index and serializer in the
// client version v. false (nothing written): v's class has no such field, and the caller writes
// no value either.
func dataHead(w *wire.Writer, v *version.Version, f edField) bool {
	if v == nil {
		v = version.Newest
	}
	i, s, ok := v.EntityDataField(f.class, f.field)
	if !ok {
		return false
	}
	w.Byte(i)
	w.VarInt(s)
	return true
}

// writeIntData writes an int entity data entry.
func writeIntData(w *wire.Writer, v *version.Version, f edField, val int32) {
	if dataHead(w, v, f) {
		w.VarInt(val)
	}
}
