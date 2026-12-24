package bridge

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"delta/core/internal/blocks"
	"delta/core/internal/share"

	"github.com/ezchr/go-mcjava/latest"

	"github.com/sandertv/gophertunnel/minecraft"
	"github.com/sandertv/gophertunnel/minecraft/protocol"
	"github.com/sandertv/gophertunnel/minecraft/protocol/packet"
)

// Remote is one connection to a Bedrock server: the gophertunnel client logged in as the
// player's Bedrock account, and the block palette its StartGame defined.
type Remote struct {
	p      *Player
	conn   *minecraft.Conn
	log    *slog.Logger
	target string
	gd     minecraft.GameData
	pal    *blocks.Palette

	done      chan struct{}
	closeOnce sync.Once
	// ended is closed when the read loop and the connection are gone (wait).
	ended  chan struct{}
	loaded bool // the loading screen end was sent (p.mu)
	stats  chunkStats
	// clocks are the server's world clock names by id (SyncWorldClocks, BDS 1.26.60+). p.mu.
	clocks map[uint64]string
	// testOut is what was written to a Remote without a connection (tests).
	testOut []packet.Packet
	// jpack is the Java pack converted from the server's resource packs (packs.go; nil: none).
	jpack *javaPack
	// offhandLast is the offhand item last announced to the server (offhand.go; p.mu).
	offhandLast protocol.ItemInstance
	offhandSent bool
}

// dialTimeout is how long a join may go without a packet from the server. A join that keeps
// receiving data (a big pack downloading) is not cut off, however long it takes.
const dialTimeout = 90 * time.Second

// dialRemote connects to target (host:port, tcp:host:port) and spawns. It does not touch the
// player's state and must be called without p.mu.
func (p *Player) dialRemote(target string) (*Remote, error) {
	// The limit is for a server that stops answering: while data flows (a big pack downloading)
	// it keeps moving, so a join takes as long as the server's data needs.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	p.mu.Lock()
	if p.gone {
		p.mu.Unlock()
		return nil, errors.New("the player left")
	}
	p.dialCancel = cancel
	p.mu.Unlock()
	defer func() {
		p.mu.Lock()
		p.dialCancel = nil
		p.mu.Unlock()
	}()
	start := time.Now()
	var last, got atomic.Int64
	last.Store(start.UnixNano())
	go func() {
		t := time.NewTicker(time.Second)
		defer t.Stop()
		shown := int64(0)
		for {
			select {
			case <-ctx.Done():
				return
			case now := <-t.C:
				if packReads.Load() > 0 {
					last.Store(now.UnixNano()) // reading the server's packs from disk is progress
				}
				if now.UnixNano()-last.Load() > int64(dialTimeout) {
					cancel()
					return
				}
				if mb := got.Load() >> 20; mb >= 8 && mb != shown && now.Sub(start) > 5*time.Second {
					shown = mb
					w := p.pk()
					writeText(w, fmt.Sprintf("§7Loading the server's data: %d MB", mb))
					p.send(latest.ClientboundPlaySetActionBarText, w)
				}
			}
		}
	}()
	conn, err := p.dialWatched(ctx, target, func(n int) {
		last.Store(time.Now().UnixNano())
		got.Add(int64(n))
	})
	if err != nil {
		return nil, err
	}
	p.log.Debug("joined the server", "took", time.Since(start).Round(time.Millisecond))
	p.keepSkin(conn.IdentityData().XUID)
	gd := conn.GameData()
	share.Items(gd.Items) // in place: the connection keeps the lists too
	pal, err := blocks.NewPalette(gd.CustomBlocks, gd.UseBlockNetworkIDHashes)
	if err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("block palette: %w", err)
	}
	r := &Remote{p: p, conn: conn, log: p.log.With("target", target), target: target, gd: gd, pal: pal,
		done: make(chan struct{}), ended: make(chan struct{})}
	if len(conn.ResourcePacks()) > 0 {
		w := p.pk()
		writeText(w, "§7Converting the server's packs for Java...")
		p.send(latest.ClientboundPlaySetActionBarText, w)
	}
	r.jpack = p.javaPackFor(conn, gd, pal) // packs.go: before the palette is used
	if pal.Custom > 0 || pal.Unmapped > 0 {
		r.log.Info("blocks without a Java equivalent", "custom", pal.Custom, "customShownAs", blocks.CustomStandIn,
			"unmappedStates", pal.Unmapped, "unmappedShownAs", "minecraft:stone")
	}
	r.log.Debug("connected", "dimension", gd.Dimension, "pos", gd.PlayerPosition, "gamemode", gd.PlayerGameMode,
		"states", len(pal.States), "custom", pal.Custom, "hashes", gd.UseBlockNetworkIDHashes, "items", len(gd.Items))
	return r, nil
}

// dial makes the Bedrock connection: logged in with the identity provider's login, spawned.
func (p *Player) dial(ctx context.Context, target string) (*minecraft.Conn, error) {
	return p.dialWatched(ctx, target, nil)
}

// dialWatched is dial with seen called with the size of every packet of the login.
func (p *Player) dialWatched(ctx context.Context, target string, seen func(int)) (*minecraft.Conn, error) {
	d := minecraft.Dialer{
		ErrorLog: p.log.With("conn", target),
		// Resource packs are converted for the Java client (packs.go; off by default).
		DownloadResourcePack: packDownload,
		ResourcePackCache:    packCache(),
		// Vanilla BDS sends batches of more than the 16 MB default (crafting data, creative items).
		MaxDecompressedLen: 256 << 20,
	}
	if seen != nil {
		d.PacketFunc = func(_ packet.Header, payload []byte, _, _ net.Addr) { seen(len(payload)) }
	}
	lg := p.login
	if lg == nil {
		lg = &BedrockLogin{}
	}
	if lg.TokenSource != nil {
		d.TokenSource = lg.TokenSource
	} else {
		d.IdentityData = lg.IdentityData
		if d.IdentityData.DisplayName == "" {
			d.IdentityData.DisplayName = p.name
		}
	}
	if !legacyLogin {
		// A Windows 1.26.60 client's login: its client data, the player's skin (clientdata.go,
		// skin.go), unless the identity provider made the client data itself.
		if lg.ClientData != nil {
			d.ClientData = *lg.ClientData
		} else {
			d.ClientData = p.clientData(ctx, target)
		}
		// An online (xuidforward) login: the plugin hook trusts the login by its loopback
		// source AND the per-start secret in the Nonce field, and checks SelfSignedId against
		// uuid5(namespace, xuid). Set both here so the derived XUID is written into BDS; the
		// secret is never logged. Offline logins leave the client data untouched.
		if lg.selfSignedID != "" {
			d.ClientData.SelfSignedID = lg.selfSignedID
		}
		if lg.trustSecret != "" {
			d.ClientData.Nonce = lg.trustSecret
		}
		// Keep the derived XUID in the offline login: gophertunnel clears XBL identity data
		// (including XUID) before EncodeOffline unless this is set, which would drop the XUID
		// the hook needs to stage. Only for an online (hook) login.
		if lg.selfSignedID != "" {
			d.KeepXBLIdentityData = true
		}
		d.ClientLogin = true
	}
	if lg.endgate != nil {
		// Endstone [proxies.endgate] (endgate.go): keep the derived XUID in the login (it becomes
		// the signed xid claim) and let the NetherNet dial rewrite the login with the forwarding key.
		d.KeepXBLIdentityData = true
		if !strings.HasPrefix(target, netherNetPrefix) && !(lg.endgate.sign != nil && strings.HasPrefix(target, "tcp:")) {
			return nil, fmt.Errorf("endgate forwarding needs this server on transport=nethernet (target %s)", target)
		}
		ctx = withEndgate(ctx, lg.endgate)
	}
	if lg.inProcess {
		d.KeepXBLIdentityData = true
	}
	network, addr := "raknet", target
	if a, ok := strings.CutPrefix(addr, inProcessPrefix); ok {
		network, addr = inProcessNetwork, "127.0.0.1:19132" // a UDP address, as the login must hold; the server is in ctx
		ctx = p.inProcessContext(ctx, a)
	} else if a, ok := strings.CutPrefix(addr, "tcp:"); ok {
		network, addr = "tcp", a
		if lg.endgate != nil && lg.endgate.sign != nil {
			network = tcpSignedNetwork // the claim Beacon signed (tcpsigned.go)
		}
	} else if a, ok := strings.CutPrefix(addr, netherNetPrefix); ok {
		network, addr = netherNetNetwork, netherNetURL(a) // nethernet.go
	}
	if !strings.Contains(addr, ":") {
		addr += ":19132"
	}
	start := time.Now()
	conn, err := d.DialContext(ctx, network, addr)
	if err != nil {
		return nil, err
	}
	dialed := time.Now()
	if err := conn.DoSpawnContext(ctx); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("spawn: %w", err)
	}
	loginSpawned(conn) // logintrace.go
	// Where a join's time goes: when each step of the login arrived, counted from the dial.
	// Now what the player sees: every chunk the server sends is kept, so one past their view costs memory
	// for nothing. Two more than that, for the light at the edge and servers that hold the last ones back.
	if n := min(p.viewDistance+2, fullChunkRadius); p.viewDistance > 0 && n != minecraft.LoginChunkRadius {
		_ = conn.WritePacket(&packet.RequestChunkRadius{ChunkRadius: n, MaxChunkRadius: clientMaxChunkRadius})
	}
	stages := ""
	for _, st := range conn.LoginStages() {
		stages += fmt.Sprintf("%s +%dms ", st.Name, st.At.Sub(start).Milliseconds())
	}
	p.log.Debug("bedrock login", "stages", stages, "dialed", dialed.Sub(start).Round(time.Millisecond), "spawned", time.Since(start).Round(time.Millisecond))
	return conn, nil
}

// write sends a packet to the server (buffered by gophertunnel, flushed every tick).
func (r *Remote) write(pk packet.Packet) {
	if r.conn == nil { // tests: a Remote without a connection keeps what was written
		r.testOut = append(r.testOut, pk)
		return
	}
	r.p.traceBedrock("delta>bds", pk) // gametrace.go
	if err := r.conn.WritePacket(pk); err != nil {
		r.log.Debug("write", "packet", fmt.Sprintf("%T", pk), "err", err)
	}
}

// Write sends a packet to the player's current server, if there is one. p.mu must be held.
func (p *Player) Write(pk packet.Packet) {
	if p.rem != nil {
		p.rem.write(pk)
	}
}

func (r *Remote) closed() bool {
	select {
	case <-r.done:
		return true
	default:
		return false
	}
}

// close closes the connection (without blocking the caller).
func (r *Remote) close(reason string) {
	r.closeOnce.Do(func() {
		close(r.done)
		r.log.Debug("connection closed", "reason", reason)
		if n := r.pal.UnknownIDs(); n > 0 {
			r.log.Info("unknown block runtime ids were shown as air", "count", n)
		}
		goSafe("bedrock close", func() { _ = r.conn.Close() }, nil)
	})
}

// startReading starts the read loop (after the player was put on this connection).
func (r *Remote) startReading() {
	r.p.goSafe("bedrock read", r.readLoop)
}

// wait waits until the read loop ended (at most d).
func (r *Remote) wait(d time.Duration) {
	select {
	case <-r.ended:
	case <-time.After(d):
		r.log.Warn("bedrock read loop did not end in time")
	}
}

// readLoop handles the server's packets until the connection ends.
func (r *Remote) readLoop() {
	defer close(r.ended)
	p := r.p
	goSafe("chunk stats", r.logChunkStats, nil)
	p.after(3*time.Second, "loading end", func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		if p.rem == r {
			r.finishLoading()
		}
	})
	for {
		pk, err := r.conn.ReadPacket()
		if err != nil {
			if r.closed() {
				return
			}
			p.locked("bedrock end", func() {
				if p.rem == r {
					p.remoteEnded(r.endReason(err, ""))
				}
			})
			r.close("read: " + err.Error())
			return
		}
		if captureDir != "" {
			r.capture(pk)
		}
		current := true
		if !p.locked(fmt.Sprintf("bedrock packet %T", pk), func() {
			if p.rem != r {
				current = false
				return
			}
			p.dispatchBedrock(pk)
		}) || !current {
			r.close("translator stopped")
			return
		}
	}
}

// remoteEnded ends the Java connection after the server ended the Bedrock one (kick, server
// stop): the Java player gets the server's reason. p.mu is held.
func (p *Player) remoteEnded(reason string) {
	r := p.rem
	p.rem = nil
	if r != nil {
		r.close(reason)
	}
	if p.gone {
		return
	}
	p.log.Info("server ended the connection", "reason", reason)
	p.java.Disconnect(reason)
}

// endReason is what the player reads when the connection to target ended with err (or a
// Disconnect packet's message): "Kicked by <world>: <reason>" or "Lost connection to <world>".
func (r *Remote) endReason(err error, message string) string {
	return r.leaveReason(err, message) // leave.go
}

// targetName is a target as the player reads it.
func targetName(string) string { return "the server" }

// finishLoading marks the client's loading screen as over: vanilla servers do not move the player
// (nor accept its interactions) before. The dialer already sends the login's loading screen start
// and end, as the client does (a second start after the end got a BDS 26.70 player kicked as an
// unreadable packet), so nothing more is sent here. p.mu is held.
func (r *Remote) finishLoading() {
	r.loaded = true
}

func init() {
	OnBedrock(packet.IDDisconnect, func(p *Player, pk *packet.Disconnect) {
		reason := p.rem.endReason(nil, pk.Message)
		if pk.Message == "" {
			reason = p.rem.endReason(errors.New("disconnected"), "disconnected")
		}
		p.remoteEnded(reason)
	})
	OnBedrock(packet.IDNetworkStackLatency, func(p *Player, pk *packet.NetworkStackLatency) {
		if pk.NeedsResponse {
			// The vanilla client answers with the timestamp times 1,000,000 (a unit mix-up in the
			// game), and plugins that wait for the client to have processed something check for
			// exactly that: endstone-inventoryui sends one after its fake chest and only opens the
			// menu on that answer, so with the plain echo its menus never opened for Java players.
			t := pk.Timestamp
			if t > -nslScaleLimit && t < nslScaleLimit {
				t *= 1_000_000
			}
			p.Write(&packet.NetworkStackLatency{Timestamp: t})
		}
	})
	OnBedrock(packet.IDPacketViolationWarning, func(p *Player, pk *packet.PacketViolationWarning) {
		p.log.Warn("server says a packet we sent was bad", "type", pk.Type, "severity", pk.Severity, "packet", pk.PacketID, "context", pk.ViolationContext)
	})
	// Answered by gophertunnel or of no use to a Java client.
	for _, id := range []uint32{packet.IDPlayStatus, packet.IDChunkRadiusUpdated, packet.IDResourcePacksInfo,
		packet.IDBiomeDefinitionList, packet.IDCreativeContent, packet.IDCraftingData, packet.IDItemRegistry} {
		OnBedrock(id, func(*Player, packet.Packet) {})
	}
}

// nslScaleLimit keeps the client's x1,000,000 answer to a NetworkStackLatency within int64.
const nslScaleLimit = math.MaxInt64 / 1_000_000

// eyeHeight is how far above the feet Bedrock puts a player's position.
const eyeHeight = 1.62

// refused reports whether a dial found nothing listening (a UDP port unreachable answer included).
func refused(err error) bool {
	return errors.Is(err, syscall.ECONNREFUSED) || strings.Contains(err.Error(), "connection refused")
}

// captureDir, when set (option capture_dir), is where the LevelChunk and SubChunk
// packets are recorded for tests (testdata/*.bin.gz, see world_capture_test.go).
var captureDir string

// capture appends pk to <captureDir>/<player>.bin when it is a chunk packet: per packet the id
// (uint32 LE), the length (uint32 LE) and the payload as gophertunnel marshals it.
func (r *Remote) capture(pk packet.Packet) {
	switch pk.(type) {
	case *packet.LevelChunk, *packet.SubChunk:
	default:
		return
	}
	buf := new(bytes.Buffer)
	pk.Marshal(protocol.NewWriter(buf, 0))
	f, err := os.OpenFile(filepath.Join(captureDir, r.p.name+".bin"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	var hdr [8]byte
	binary.LittleEndian.PutUint32(hdr[:4], pk.ID())
	binary.LittleEndian.PutUint32(hdr[4:], uint32(buf.Len()))
	_, _ = f.Write(hdr[:])
	_, _ = f.Write(buf.Bytes())
}

// fullChunkRadius is the chunk radius asked of the server (it gives its own view distance when
// that is less).
const fullChunkRadius = 16

// clientMaxChunkRadius is the most chunks a Windows PC says it can take, whatever radius it asks for.
const clientMaxChunkRadius = 28
