package bridge

import (
	"compress/gzip"
	"encoding/json"
	"os"
	"testing"

	"github.com/ezchr/go-mcjava/version"
	"github.com/ezchr/go-mcjava/wire"
	"github.com/sandertv/gophertunnel/minecraft/protocol/packet"
)

// parserProps is how many property bytes a client reads after each parser it knows, by
// command_argument_type key (26.3 and 26.4 keys). -1: a VarInt (26.3's brigadier:string).
var parserProps = map[string]int{
	"brigadier:float": 1, "brigadier:integer": 1, "brigadier:string": -1,
	"minecraft:float": 1, "minecraft:integer": 1,
	"minecraft:word": 0, "minecraft:quoted_string": 0, "minecraft:greedy_string": 0,
	"minecraft:entity": 1, "minecraft:score_holder": 1,
	"minecraft:block_pos": 0, "minecraft:vec3": 0, "minecraft:message": 0, "minecraft:operation": 0, "minecraft:angle": 0,
}

// decodeTreeFor reads a commands packet body the way a client of version v does: parser ids
// from v's command_argument_type, their properties and v's ask_server form. It fails on an id v
// lacks, on a property layout that leaves bytes over or short, or on a child or redirect index
// out of range (the Velocity "Index 105 out of bounds for length 8" of a desynced tree).
func decodeTreeFor(t *testing.T, v *version.Version, b []byte) int {
	t.Helper()
	newest := v.Protocol >= version.Newest.Protocol
	names := map[int32]string{}
	for key := range parserProps {
		if id := v.BuiltinID("minecraft:command_argument_type", key); id >= 0 {
			names[id] = key
		}
	}
	r := wire.NewReader(b)
	count := r.VarInt()
	for i := int32(0); i < count && r.Err == nil; i++ {
		flags := r.Byte()
		for c := r.VarInt(); c > 0; c-- {
			if ch := r.VarInt(); ch < 0 || ch >= count {
				t.Fatalf("node %d: child %d of %d nodes", i, ch, count)
			}
		}
		if flags&flagRedirect != 0 {
			if rd := r.VarInt(); rd < 0 || rd >= count {
				t.Fatalf("node %d: redirect %d of %d nodes", i, rd, count)
			}
		}
		if flags&3 == nodeRoot {
			continue
		}
		name := r.String(32767)
		if flags&3 != nodeArgument {
			continue
		}
		id := r.VarInt()
		key, ok := names[id]
		if !ok {
			t.Fatalf("node %d %q: parser id %d is not one this test knows for protocol %d", i, name, id, v.Protocol)
		}
		if key == "minecraft:vec3" && newest { // auto_center
			r.Byte()
		}
		switch n := parserProps[key]; {
		case n < 0:
			r.VarInt()
		case n > 0:
			if b := r.Byte(); b != 0 && (key == "brigadier:float" || key == "brigadier:integer" || key == "minecraft:float" || key == "minecraft:integer") {
				t.Fatalf("node %d %q (%s): range flags set", i, name, key)
			}
		}
		if flags&flagSuggestions != 0 {
			if newest {
				if r.VarInt() != 0 {
					t.Fatalf("node %d: suggestion type is not ask_server", i)
				}
			} else if s := r.String(32767); s != "minecraft:ask_server" {
				t.Fatalf("node %d: suggestion type %q", i, s)
			}
		}
	}
	if root := r.VarInt(); root != 0 || r.Err != nil || r.Len() != 0 {
		t.Fatalf("protocol %d: root %d, err %v, %d bytes left", v.Protocol, root, r.Err, r.Len())
	}
	return int(count)
}

// TestCommandTreeEachVersion encodes the bridge's tree and a real BDS tree for the newest Java
// version (26.4: renumbered parser types, string split in three, ask_server a VarInt) and an
// older one, and reads each back with that version's layout. Parser ids were the 26.3 ones
// read as 26.4 ids once 26.4 became the newest version: brigadier:string (5) became
// minecraft:column_pos and its property byte shifted the rest, so Velocity and the client
// failed to decode the tree.
func TestCommandTreeEachVersion(t *testing.T) {
	f, err := os.Open("testdata/bds_commands.json.gz")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	var pk packet.AvailableCommands
	if err := json.NewDecoder(zr).Decode(&pk); err != nil {
		t.Fatal(err)
	}
	for _, proto := range []int32{version.Newest.Protocol, 777} {
		v := version.ByProtocol(proto)
		if v == nil {
			t.Fatalf("no version %d", proto)
		}
		for _, pkc := range []*packet.AvailableCommands{nil, testCommands(), &pk} {
			tr := newCmdTree()
			localTree(tr)
			if pkc != nil {
				tr.addBedrock(pkc)
			}
			tr.resolve()
			var w wire.Writer
			tr.encode(&w, v)
			if n := decodeTreeFor(t, v, w.B); n != len(tr.nodes) {
				t.Fatalf("protocol %d: %d nodes read, %d sent", proto, n, len(tr.nodes))
			}
		}
	}
}
