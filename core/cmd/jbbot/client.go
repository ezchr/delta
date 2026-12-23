package main

import (
	"fmt"
	"log"
	"strings"

	"github.com/ezchr/go-mcjava/latest"
	"github.com/ezchr/go-mcjava/wire"
)

// What a real client would have on screen: the chunks it keeps (it silently drops one that comes further than
// 3 chunks outside its view distance), the open window, the maps and the sidebar lines. Step "client" logs it.
type clientView struct {
	view   int32
	centre [2]int32
	have   map[[2]int32]bool
	drops  int
	window int32
	maps   map[int32]int
	lines  map[string]bool
	skins  int
	bare   []string
	top    []string // map number: its most used colour
}

var cv = clientView{have: map[[2]int32]bool{}, maps: map[int32]int{}, lines: map[string]bool{}}

func (v *clientView) near(k [2]int32, d int32) bool {
	x, z := k[0]-v.centre[0], k[1]-v.centre[1]
	return x >= -d && x <= d && z >= -d && z <= d
}

func init() {
	packetHooks = append(packetHooks, func(b *bot, id int32, body []byte) {
		r := wire.NewReader(body)
		switch id {
		case latest.ClientboundPlayLogin:
			r.Int32()
			r.Bool()
			for n := r.VarInt(); n > 0; n-- {
				r.String(256)
			}
			r.VarInt()
			cv.view = r.VarInt()
		case latest.ClientboundPlaySetChunkCacheCenter:
			cv.centre = [2]int32{r.VarInt(), r.VarInt()}
		case latest.ClientboundPlayLevelChunkWithLight:
			k := [2]int32{r.Int32(), r.Int32()}
			if !cv.near(k, cv.view+3) {
				cv.drops++
				return
			}
			// The client's store is a square that wraps: a new column takes the place of the one 2*(view+3)+1 away.
			n := 2*(cv.view+3) + 1
			for o := range cv.have {
				if o != k && (o[0]-k[0])%n == 0 && (o[1]-k[1])%n == 0 {
					delete(cv.have, o)
				}
			}
			cv.have[k] = true
		case latest.ClientboundPlayForgetLevelChunk:
			v := r.Int64()
			delete(cv.have, [2]int32{int32(uint32(v)), int32(uint32(uint64(v) >> 32))})
		case latest.ClientboundPlayOpenScreen:
			cv.window = r.VarInt()
			typ := r.VarInt()
			log.Printf("WINDOW %d type %d title %q", cv.window, typ, r.B[max(0, len(r.B)-60):])
		case latest.ClientboundPlayContainerClose:
			log.Printf("WINDOW %d closed by the server", cv.window)
			cv.window = 0
		case latest.ClientboundPlayContainerSetContent:
			w, _, n := r.VarInt(), r.VarInt(), r.VarInt()
			if w != 0 {
				log.Printf("WINDOW %d content: %d slots, %d bytes", w, n, len(body))
			}
		case latest.ClientboundPlayMapItemData:
			m := r.VarInt()
			cv.maps[m]++
			if len(body) > 200 {
				n := map[byte]int{}
				for _, c := range body[len(body)-min(len(body)-12, 128*128):] {
					n[c]++
				}
				best := byte(0)
				for c := range n {
					if n[c] > n[best] {
						best = c
					}
				}
				if len(n) > 3 {
					log.Printf("MAP %d colours %v", m, n)
				}
				cv.top = append(cv.top, fmt.Sprintf("%d:%d", m, best))
			}
		case latest.ClientboundPlaySetScore:
			holder, obj := r.String(32767), r.String(32767)
			cv.lines[obj+"|"+holder] = true
		case latest.ClientboundPlayResetScore:
			holder := r.String(32767)
			if r.Bool() {
				delete(cv.lines, r.String(32767)+"|"+holder)
			}
		case latest.ClientboundPlaySetObjective:
			name := r.String(32767)
			if r.Byte() == 1 {
				for k := range cv.lines {
					if strings.HasPrefix(k, name+"|") {
						delete(cv.lines, k)
					}
				}
			}
		case latest.ClientboundPlayPlayerInfoUpdate:
			if s := string(body); strings.Contains(s, "textures") {
				cv.skins++
			} else if body[0]&1 != 0 {
				cv.bare = append(cv.bare, strings.ToValidUTF8(string(body[min(18, len(body)):min(36, len(body))]), "."))
			}
		}
	})
}

// report logs the client's state. b.mu is held.
func (v *clientView) report() {
	missing := 0
	for x := -v.view; x <= v.view; x++ {
		for z := -v.view; z <= v.view; z++ {
			if x*x+z*z <= (v.view-1)*(v.view-1) && !v.have[[2]int32{v.centre[0] + x, v.centre[1] + z}] {
				missing++
			}
		}
	}
	log.Printf("CLIENT view %d centre %v chunks %d missing %d dropped %d window %d maps %d sidebar lines %d skins %d map colours %v",
		v.view, v.centre, len(v.have), missing, v.drops, v.window, len(v.maps), len(v.lines), v.skins, v.top[max(0, len(v.top)-30):])
}
