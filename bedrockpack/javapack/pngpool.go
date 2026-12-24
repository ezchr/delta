package javapack

import (
	"image"
	"image/png"
	"io"
	"sync"
)

// pngPool lets the PNG encoders use a compressor again: a new one takes over 1 MB, and a pack has
// hundreds of pictures.
type pngPool struct{ p sync.Pool }

func (p *pngPool) Get() *png.EncoderBuffer {
	b, _ := p.p.Get().(*png.EncoderBuffer)
	return b
}
func (p *pngPool) Put(b *png.EncoderBuffer) { p.p.Put(b) }

// pngFast writes a picture on the way: the zip writes each again, small (optimizePNG).
var pngFast = png.Encoder{BufferPool: &pngPool{}}

func encodePNG(w io.Writer, m image.Image) error { return pngFast.Encode(w, m) }
