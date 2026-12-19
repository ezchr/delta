package javapack

import "strings"

// Picture files the client takes for a texture path written without its extension, in the order
// it tries them: the image list of aih_get_file_extension_list_by_kind is .tga, .png, .jpg, .jpeg
// (then .hdr and .ktx, which UI pictures do not use), and ResourcePackLoader::load returns the
// first one the pack has.
var picExts = []string{".tga", ".png", ".jpg", ".jpeg"}

// picRank is the precedence of a picture extension (lower wins), -1 when it is no picture.
func picRank(ext string) int {
	for i, e := range picExts {
		if e == ext {
			return i
		}
	}
	return -1
}

// trimPicExt drops a picture extension from a texture path: packs may write it or leave it out.
func trimPicExt(p string) string {
	for _, e := range picExts {
		if strings.HasSuffix(strings.ToLower(p), e) {
			return p[:len(p)-len(e)]
		}
	}
	return p
}
