package javapack

import "strings"

// Picture files the client takes for a texture path written without its extension. The 26.70
// client keeps ".png", ".jpg" and ".jpeg" side by side as one list of image extensions, with
// ".tga" read by its own loader. A .png wins, then a .tga (as before), then .jpg and .jpeg.
var picExts = []string{".png", ".tga", ".jpg", ".jpeg"}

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
