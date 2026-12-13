package bridge

import "github.com/ezchr/go-mcjava/version"

// newestIndex is the index of f in the newest version, which the tests read back.
func newestIndex(f edField) byte {
	i, _, _ := version.Newest.EntityDataField(f.class, f.field)
	return i
}

var (
	displayInterpDelay    = newestIndex(edDisplayInterpDelay)
	displayInterpDuration = newestIndex(edDisplayInterpDuration)
	displayPosInterp      = newestIndex(edDisplayPosInterp)
	displayTranslation    = newestIndex(edDisplayTranslation)
	displayScaleIdx       = newestIndex(edDisplayScale)
	displayLeftRotation   = newestIndex(edDisplayLeftRotation)
	displayItemIdx        = newestIndex(edItemDisplayItem)
	interactionWidth      = newestIndex(edInteractionWidth)
	mannequinSkinParts    = newestIndex(edPlayerSkinParts)
	mannequinProfile      = newestIndex(edMannequinProfile)
	mannequinDescription  = newestIndex(edMannequinDescription)
	serVector3Data        = version.Newest.EntityDataSerializer("VECTOR3")
	serQuaternion         = version.Newest.EntityDataSerializer("QUATERNION")
	serProfile            = version.Newest.EntityDataSerializer("RESOLVABLE_PROFILE")
	serBool               = version.Newest.EntityDataSerializer("BOOLEAN")
	serByte               = version.Newest.EntityDataSerializer("BYTE")
	serFloat              = version.Newest.EntityDataSerializer("FLOAT")
	serInt                = version.Newest.EntityDataSerializer("INT")
	serItemStack          = version.Newest.EntityDataSerializer("ITEM_STACK")
	serOptBlockPos        = version.Newest.EntityDataSerializer("OPTIONAL_BLOCK_POS")
	serOptComponent       = version.Newest.EntityDataSerializer("OPTIONAL_COMPONENT")
	serPose               = version.Newest.EntityDataSerializer("POSE")
	serVillagerData       = version.Newest.EntityDataSerializer("VILLAGER_DATA")
)
