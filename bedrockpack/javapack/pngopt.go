package javapack

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"encoding/json"
	"hash/crc32"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"slices"
	"strings"
	"sync"
)

// The last step over every picture of the pack (zip): the same pixels in the smallest PNG found
// among a palette, grey or true colour, and the row filters. The client turns every PNG into
// 4 bytes a pixel as it reads it, so only the pack's size changes.

// optimizePNG is b written smaller, or b itself. clear drops the colour of fully clear pixels:
// only for pictures the client never filters or mipmaps (fontPictures).
func optimizePNG(b []byte, clear bool) []byte {
	cfg, err := png.DecodeConfig(bytes.NewReader(b))
	if err != nil || cfg.Width > maxTexture || cfg.Height > maxTexture || cfg.Width*cfg.Height > 1<<24 {
		return b
	}
	switch cfg.ColorModel {
	case color.RGBA64Model, color.NRGBA64Model, color.Gray16Model:
		return b // 16 bits a channel: kept
	}
	src, err := png.Decode(bytes.NewReader(b))
	if err != nil {
		return b
	}
	r := src.Bounds()
	img := image.NewNRGBA(image.Rect(0, 0, r.Dx(), r.Dy()))
	switch s := src.(type) {
	case *image.NRGBA:
		for y := range r.Dy() {
			copy(img.Pix[y*img.Stride:][:4*r.Dx()], s.Pix[y*s.Stride:])
		}
	case *image.Paletted:
		pal := make([]color.NRGBA, len(s.Palette))
		for i, c := range s.Palette {
			pal[i] = color.NRGBAModel.Convert(c).(color.NRGBA)
		}
		for y := range r.Dy() {
			for x := range r.Dx() {
				if i := int(s.Pix[y*s.Stride+x]); i < len(pal) {
					img.SetNRGBA(x, y, pal[i])
				}
			}
		}
	default:
		draw.Draw(img, img.Bounds(), src, r.Min, draw.Src)
	}
	if clear {
		for i := 0; i < len(img.Pix); i += 4 {
			if img.Pix[i+3] == 0 {
				img.Pix[i], img.Pix[i+1], img.Pix[i+2] = 0, 0, 0
			}
		}
	}
	best := b
	try := func(c []byte) {
		if c != nil && len(c) < len(best) {
			best = c
		}
	}
	depth := 0 // bits a pixel of the palette, 0: more colours than a palette holds
	if pal, idx := palette(img); pal != nil {
		switch {
		case len(pal) <= 2:
			depth = 1
		case len(pal) <= 4:
			depth = 2
		case len(pal) <= 16:
			depth = 4
		default:
			depth = 8
		}
		try(palettePNG(img.Rect.Dx(), img.Rect.Dy(), depth, pal, idx))
	}
	if depth == 0 || depth == 8 {
		try(truePNG(img))
	}
	return best
}

// palette is the picture's colours, the ones that are not opaque first (tRNS ends there), and
// each pixel's; nil with more than 256.
func palette(img *image.NRGBA) ([]color.NRGBA, []byte) {
	index := map[uint32]int{}
	var pal []uint32
	at := make([]byte, len(img.Pix)/4)
	last, lastAt := uint32(0), -1
	for i := range at {
		c := binary.BigEndian.Uint32(img.Pix[4*i:])
		if c != last || lastAt < 0 {
			j, ok := index[c]
			if !ok {
				if len(pal) == 256 {
					return nil, nil
				}
				j = len(pal)
				index[c] = j
				pal = append(pal, c)
			}
			last, lastAt = c, j
		}
		at[i] = byte(lastAt)
	}
	sorted := slices.Clone(pal)
	slices.SortFunc(sorted, func(a, b uint32) int {
		if x, y := a&0xFF == 0xFF, b&0xFF == 0xFF; x != y {
			if x {
				return 1
			}
			return -1
		}
		return int(int64(a) - int64(b))
	})
	var to [256]byte
	out := make([]color.NRGBA, len(sorted))
	for i, c := range sorted {
		to[index[c]] = byte(i)
		out[i] = color.NRGBA{uint8(c >> 24), uint8(c >> 16), uint8(c >> 8), uint8(c)}
	}
	for i := range at {
		at[i] = to[at[i]]
	}
	return out, at
}

func palettePNG(w, h, depth int, pal []color.NRGBA, idx []byte) []byte {
	stride := (w*depth + 7) / 8
	rows := make([]byte, h*stride)
	for y := range h {
		row := rows[y*stride:][:stride]
		for x := range w {
			bit := x * depth
			row[bit/8] |= idx[y*w+x] << (8 - depth - bit%8)
		}
	}
	var plte, trns []byte
	for _, c := range pal {
		plte = append(plte, c.R, c.G, c.B)
		if c.A != 0xFF {
			trns = append(trns, c.A)
		}
	}
	// Palette rows compress best as they are.
	data := deflate(filtered(rows, h, stride, 1, 0), zlib.BestCompression)
	return pngFile(w, h, depth, 3, plte, trns, data)
}

// truePNG is img in grey or true colour, with the row filter that did best on a quick look.
func truePNG(img *image.NRGBA) []byte {
	w, h := img.Rect.Dx(), img.Rect.Dy()
	opaque, grey := true, true
	for i := 0; i < len(img.Pix); i += 4 {
		p := img.Pix[i : i+4 : i+4]
		opaque = opaque && p[3] == 0xFF
		grey = grey && p[0] == p[1] && p[1] == p[2]
	}
	bpp, kind := 4, 6
	switch {
	case opaque && grey:
		bpp, kind = 1, 0
	case opaque:
		bpp, kind = 3, 2
	}
	stride := w * bpp
	rows := make([]byte, h*stride)
	for i := range w * h {
		copy(rows[i*bpp:][:bpp], img.Pix[4*i:])
	}
	var best []byte
	size := 0
	for _, f := range []int{0, 1, 2, 4, anyFilter} {
		data := filtered(rows, h, stride, bpp, f)
		if n := len(deflate(data, zlib.BestSpeed)); best == nil || n < size {
			best, size = data, n
		}
	}
	return pngFile(w, h, 8, kind, nil, nil, deflate(best, zlib.BestCompression))
}

// anyFilter picks each row's filter by the smallest sum of its bytes as signed numbers.
const anyFilter = 5

// filtered is the rows with their filter bytes: PNG's filter f, or anyFilter.
func filtered(rows []byte, h, stride, bpp, f int) []byte {
	out := make([]byte, h*(stride+1))
	var try [5][]byte
	for i := range try {
		try[i] = make([]byte, stride)
	}
	zero := make([]byte, stride)
	prev := zero
	for y := range h {
		row := rows[y*stride:][:stride]
		lo, hi := f, f+1
		if f == anyFilter {
			lo, hi = 0, 5
		}
		use, least := lo, -1
		for k := lo; k < hi; k++ {
			to := try[k]
			for x := range stride {
				var a, c byte
				b := prev[x]
				if x >= bpp {
					a, c = row[x-bpp], prev[x-bpp]
				}
				switch k {
				case 0:
					to[x] = row[x]
				case 1:
					to[x] = row[x] - a
				case 2:
					to[x] = row[x] - b
				case 3:
					to[x] = row[x] - byte((int(a)+int(b))/2)
				case 4:
					to[x] = row[x] - paeth(a, b, c)
				}
			}
			if f != anyFilter {
				use = k
				break
			}
			sum := 0
			for _, v := range to {
				sum += int(min(v, -v))
			}
			if least < 0 || sum < least {
				use, least = k, sum
			}
		}
		o := out[y*(stride+1):]
		o[0] = byte(use)
		copy(o[1:], try[use])
		prev = row
	}
	return out
}

func paeth(a, b, c byte) byte {
	p := int(a) + int(b) - int(c)
	pa, pb, pc := abs(p-int(a)), abs(p-int(b)), abs(p-int(c))
	switch {
	case pa <= pb && pa <= pc:
		return a
	case pb <= pc:
		return b
	}
	return c
}

var zlibWriters [2]sync.Pool // BestSpeed, BestCompression

func deflate(data []byte, level int) []byte {
	pool := &zlibWriters[0]
	if level == zlib.BestCompression {
		pool = &zlibWriters[1]
	}
	var out bytes.Buffer
	zw, _ := pool.Get().(*zlib.Writer)
	if zw == nil {
		zw, _ = zlib.NewWriterLevel(&out, level)
	} else {
		zw.Reset(&out)
	}
	zw.Write(data)
	zw.Close()
	pool.Put(zw)
	return out.Bytes()
}

func pngFile(w, h, depth, kind int, plte, trns, data []byte) []byte {
	out := []byte("\x89PNG\r\n\x1a\n")
	chunk := func(name string, body []byte) {
		out = binary.BigEndian.AppendUint32(out, uint32(len(body)))
		at := len(out)
		out = append(out, name...)
		out = append(out, body...)
		out = binary.BigEndian.AppendUint32(out, crc32.ChecksumIEEE(out[at:]))
	}
	head := binary.BigEndian.AppendUint32(nil, uint32(w))
	head = binary.BigEndian.AppendUint32(head, uint32(h))
	chunk("IHDR", append(head, byte(depth), byte(kind), 0, 0, 0))
	if plte != nil {
		chunk("PLTE", plte)
	}
	if len(trns) > 0 {
		chunk("tRNS", trns)
	}
	chunk("IDAT", data)
	chunk("IEND", nil)
	return out
}

// fontPictures are the pictures the fonts among files draw: the client samples them without
// filtering, and takes a glyph's width from what is not clear.
func fontPictures(files map[string][]byte) map[string]bool {
	out := map[string]bool{}
	for name, data := range files {
		if !strings.HasSuffix(name, ".json") || !strings.Contains(name, "/font/") {
			continue
		}
		var font struct {
			Providers []struct{ File string }
		}
		if json.Unmarshal(data, &font) != nil {
			continue
		}
		for _, p := range font.Providers {
			if ns, path, ok := strings.Cut(p.File, ":"); ok {
				out["assets/"+ns+"/textures/"+path] = true
			}
		}
	}
	return out
}
