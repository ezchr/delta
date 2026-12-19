package bridge

import (
	"context"
	"errors"
	"fmt"
	"github.com/ezchr/delta/bedrockpack/javapack"
	"github.com/ezchr/delta/bedrockpack/particles"
	"github.com/google/uuid"
	"log/slog"
	"runtime/debug"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	jchunk "github.com/ezchr/go-mcjava/chunk"
	"github.com/ezchr/go-mcjava/latest"
	jserver "github.com/ezchr/go-mcjava/server"
	"github.com/ezchr/go-mcjava/wire"
	"github.com/sandertv/gophertunnel/minecraft/protocol/packet"
)

// Player is one Java player: their Java connection, their connection to a Bedrock server (if
// any) and the translator state between the two. Everything the translator keeps is guarded by
// mu: every Bedrock and Java packet handler and every tick runs with it held, in order, so
// handlers never need locks of their own. Handlers must not block (writes to either side are
// queued); anything slow (dialing, HTTP) runs on its own goroutine and takes mu when done.
type Player struct {
	// dialCancel stops the dial in progress (dialRemote; p.mu).
	dialCancel func()
	// home is the server the player joined (Config.Target, or what Config.Route picked): where
	// /jb reconnect goes.
	home string
	// backend is the host's name of the server the player is on (Config.Route's, then MoveTo's).
	backend string
	// hostCmds are the commands the host answers for this player (proxyhooks.go, p.mu).
	hostCmds []HostCommand
	hostQ    chan func()
	hostOnce sync.Once
	// hostJoined: HostHooks.Joined was told (Left is told when they go).
	hostJoined atomic.Bool
	// hudMarkers are the current server pack's HUD markers (javapack.Result.HudMarkers): titles
	// holding one are not shown. Set when the server is dialled.
	hudMarkers []string
	// hudView is the current server pack's HUD on the JSON UI engine (javapack.HudView): whether
	// Bedrock shows a title, subtitle or action bar text.
	hudView *javapack.HudView
	// hudPanels are those whose text the pack writes on screen (javapack.Result.HudPanels):
	// shown as a sidebar (hudpanel.go).
	hudPanels []string
	// hudPlaces is where the pack draws each of them (javapack.Result.HudPlaces): a sidebar,
	// boss bar lines or the action bar.
	hudPlaces map[string]javapack.HudPlace
	// hudSlots: the pack shows every title or action bar text as a sidebar (hudslot.go).
	hudSlots javapack.HudSlots
	hudPanel hudPanelState
	hudOv    hudOverlayState
	// sideDraw is the sidebar a pack draws (sidebar.go), sideMarkers the texts its controls cut
	// out of the sidebar's title and lines.
	sideDraw    sidebarState
	sideMarkers []string
	// formScreens are the screens that pack draws for forms (javapack.Result.FormScreens).
	formScreens []javapack.FormScreen
	// drawn is the form screen drawn in the dialog now (forms_drawn.go).
	drawn drawnState
	sets  *playerSettings // settings.go, read on first use

	// packEffects are the packs' particle effects (javapack.Result.Particles, set when the server
	// is dialled), fx the ones that run now (particles_pack.go).
	packEffects particles.Set
	fx          particles.Emitters

	log     *slog.Logger
	java    *JavaConn
	jp      *jserver.Player
	profile jserver.Profile
	info    jserver.ClientInfo
	name    string
	// login is the Bedrock login the identity provider made for this player (identity.go).
	login *BedrockLogin
	// who is the Java player as the identity provider got them (a move makes the login anew).
	who JavaPlayer
	// xuid is the XUID of the login (the same for every server).
	xuid string

	viewDistance int32

	// connecting serialises connects.
	connecting atomic.Bool
	ping       pingState // ping.go (p.mu)
	packs      packState // resource packs (packs.go, p.mu)

	mu sync.Mutex
	// rem is the Bedrock connection (nil while waiting); target what it was dialled with.
	rem    *Remote
	target string
	note   string // a line shown once in the waiting area
	gone   bool   // the Java player left

	// The Java client's view of the game.
	javaDim       string // Java dimension the client is in
	javaMode      int32  // Java game mode last sent
	tpID          int32  // last player_position id
	centre        [2]int32
	centreSent    bool
	chunkRate     float64 // chunks per tick the client asked for
	batchInFlight bool
	batchSeq      uint64    // chunk batches sent
	batchAcked    uint64    // the last chunk batch the client acknowledged (it has its columns)
	keepAlive     int64     // id of the keep-alive waiting for an answer (0: none)
	keepAliveAt   time.Time // when it was sent
	javaLoaded    bool      // the client sent player_loaded since the last login/respawn
	inWaiting     bool      // the client is in the waiting area

	// Translator state, reset for every connection (and the world for every dimension).
	world   *World        // chunks of the dimension the player is in (world.go)
	self    selfState     // own state on the server (self.go)
	mv      movement      // own movement (movement.go)
	ents    *Entities     // entity id map (entities.go, milestone 2)
	win     *Windows      // windows and inventories (windows.go, milestone 3)
	cmds    *Commands     // the server's commands (commands.go, milestone 4)
	sb      *scoreboard   // the server's scoreboard objectives (scoreboard.go)
	text    textState     // titles and chat state (text.go)
	clock   levelClock    // time and weather (self.go)
	respawn respawnState  // a death waiting for its respawn (respawn.go)
	snd     soundState    // sound translation state (sounds.go)
	npc     npcState      // the open NPC dialogue (npc.go)
	cmdb    cmdBlockState // command blocks (cmdblock.go)

	// dimLoaded tells the server the client loaded the dimension it changed to (self.go).
	dimLoaded func()

	// afterInput are packets sent right after the next PlayerAuthInput (AfterInput).
	afterInput []packet.Packet

	// Java chunk encoding scratch (world.go).
	enc *jchunk.Encoder
	col jchunk.Column
	hm  []uint64
}

func newPlayer(jp *jserver.Player) *Player {
	log := cfg.Log.With("player", jp.Profile.Name)
	p := &Player{
		log:       log,
		java:      newJavaConn(jp, log),
		jp:        jp,
		profile:   jp.Profile,
		info:      jp.Info,
		name:      jp.Profile.Name,
		chunkRate: 9,
	}
	p.viewDistance = int32(cfg.ViewDistance)
	if v := int32(jp.Info.ViewDistance); v > 1 && v < p.viewDistance {
		p.viewDistance = v
	}
	p.ents = newEntities(p)
	p.win = newWindows(p)
	p.cmds = newCommands(p)
	return p
}

var players sync.Map // lowercase Java name -> *Player

// playerByName is the online player with this Java name.
func playerByName(name string) *Player {
	if v, ok := players.Load(strings.ToLower(name)); ok {
		return v.(*Player)
	}
	return nil
}

// message tells the player something from the bridge (safe without mu).
func (p *Player) message(format string, a ...any) { p.BridgeMessage(fmt.Sprintf(format, a...)) }

// serve runs a Java player from the end of configuration until they leave.
func serve(jp *jserver.Player) {
	p := newPlayer(jp)
	if old, loaded := players.Swap(strings.ToLower(p.name), p); loaded {
		old.(*Player).java.Disconnect("You logged in from somewhere else.")
	}
	defer players.CompareAndDelete(strings.ToLower(p.name), p)
	p.log.Info("java player joined", "protocol", jp.Protocol, "addr", jp.Conn.NetConn().RemoteAddr())

	target, backend := cfg.Target, ""
	if cfg.Route != nil {
		var err error
		if target, backend, err = cfg.Route(jp.Address, jp.Conn.NetConn().LocalAddr()); err != nil {
			p.log.Info("refused: no server for this address", "host", jp.Address, "err", err)
			refuse(jp, err.Error())
			return
		}
		p.log.Info("server picked", "host", jp.Address, "server", backend)
	}
	p.home, p.backend = target, backend
	p.who = JavaPlayer{
		Name: p.name, UUID: uuid.UUID(p.profile.UUID), Properties: p.profile.Properties, Locale: p.info.Locale,
		Address: javaAddress(jp), Host: jp.Address, Backend: backend,
	}
	login, err := cfg.Identity.BedrockLogin(context.Background(), p.who)
	if err != nil {
		p.log.Info("refused: no Bedrock login", "err", err)
		refuse(jp, err.Error())
		return
	}
	p.login, p.xuid = login, login.IdentityData.XUID
	defer p.shareTextures()()

	// Connect before the Java login, so the player spawns straight into the server's world; a
	// server that takes longer than firstDialWait (busy, still starting) is waited for in the
	// waiting area instead, where the Java client is not left without packets long enough to
	// time out.
	var rem *Remote
	loggedIn := false
	p.connecting.Store(true)
	type result struct {
		r   *Remote
		err error
	}
	dialed := make(chan result, 1)
	p.goSafe("dial", func() {
		r, err := p.dialRemote(target)
		dialed <- result{r, err}
	})
	select {
	case res := <-dialed:
		p.connecting.Store(false)
		if res.err != nil {
			p.log.Info("could not join the server", "why", dialErrorText(res.err), "err", res.err)
			refuse(jp, joinErrorText(res.err))
			return
		}
		rem = res.r
	case <-time.After(firstDialWait):
		p.mu.Lock()
		p.enterWaiting(true, "")
		p.mu.Unlock()
		loggedIn = true
		p.message("Joining the server...")
		p.goSafe("dial wait", func() {
			res := <-dialed
			p.connecting.Store(false)
			if res.err != nil {
				p.log.Info("could not join the server", "why", dialErrorText(res.err), "err", res.err)
				p.java.Disconnect(joinErrorText(res.err))
				return
			}
			p.mu.Lock()
			if p.gone || p.rem != nil {
				p.mu.Unlock()
				res.r.close("not needed any more")
				return
			}
			p.enterRemote(res.r, false)
			p.mu.Unlock()
			res.r.startReading()
			p.tellHostJoined()
		})
	}
	if !loggedIn {
		p.mu.Lock()
		p.enterRemote(rem, true)
		p.mu.Unlock()
		rem.startReading()
		p.tellHostJoined()
	}
	p.run()

	p.mu.Lock()
	p.gone = true
	if p.dialCancel != nil {
		p.dialCancel() // a join still dialling gives the identity back now
	}
	rem = p.rem
	p.rem = nil
	p.mu.Unlock()
	if rem != nil {
		rem.close("Java player left")
		rem.wait(5 * time.Second)
	}
	if p.hostJoined.Load() && HostHooks.Left != nil {
		HostHooks.Left(p)
	}
	p.log.Info("java player left")
}

// tellHostJoined tells the host the player is on their first server; a refusal disconnects them.
func (p *Player) tellHostJoined() {
	if HostHooks.Joined == nil {
		return
	}
	p.goSafe("host joined", func() {
		if err := HostHooks.Joined(p); err != nil {
			msg, ok := refusedText(err)
			if !ok {
				p.log.Info("the host did not take the player", "err", err)
				return // the host is away: the server let them in, so they stay
			}
			p.log.Info("refused by the host", "why", msg)
			p.java.Disconnect(msg)
			return
		}
		p.hostJoined.Store(true)
	})
}

// joinErrorText is why a first connect failed, as the player reads it: the host's refusal as it
// is, anything else after "Could not join the server: ".
func joinErrorText(err error) string {
	if msg, ok := refusedText(err); ok {
		return msg
	}
	return "Could not join the server: " + dialErrorText(err)
}

// refuse disconnects a player in the play state before the login packet.
func refuse(jp *jserver.Player, reason string) {
	cfg.Log.Info("refused java login", "name", jp.Profile.Name, "reason", reason)
	var w wire.Writer
	writeText(&w, reason)
	_ = jp.Conn.Send(jp.Version.ClientboundPlay(latest.ClientboundPlayDisconnect), w.B)
	_ = jp.Conn.Close()
}

// profileProperty is the value of the login profile's property name ("" if it has none).
func profileProperty(pr jserver.Profile, name string) string {
	for _, p := range pr.Properties {
		if p.Name == name {
			return p.Value
		}
	}
	return ""
}

// firstDialWait is how long a login waits for its server before going to the waiting area. It stays
// under the Java client's 30s no-packet timeout; a normal join takes a few seconds, so players
// spawn straight into the world and only a server that is still starting shows the waiting area.
const firstDialWait = 20 * time.Second

// keep-alive timing, as vanilla.
const (
	keepAliveInterval = 5 * time.Second
	keepAliveTimeout  = 30 * time.Second
)

// run handles the Java client's packets and the 20 Hz tick until the connection closes.
func (p *Player) run() {
	in := make(chan javaPacket, 256)
	done := make(chan struct{})
	defer close(done)
	p.goSafe("java read", func() { p.java.readLoop(in, done) })
	tick := time.NewTicker(time.Second / 20)
	defer tick.Stop()
	ka := time.NewTicker(keepAliveInterval)
	defer ka.Stop()
	for {
		select {
		case <-p.java.Closed():
			return
		case pk := <-in:
			if pk.err != nil {
				p.log.Debug("java read", "err", pk.err)
				p.java.Close()
				return
			}
			if pk.id == latest.ServerboundPlayKeepAlive {
				p.keepAliveAnswered(pk.body)
				continue
			}
			var err error
			if !p.locked(fmt.Sprintf("java packet 0x%02x", pk.legacyID), func() {
				if p.rem == nil && !p.inWaiting {
					return // joining: no server and no waiting area yet, nothing a packet can act on
				}
				err = p.handleJava(pk)
			}) {
				return
			}
			if err != nil {
				p.log.Info("bad java packet", "id", pk.legacyID, "err", err)
				p.java.Disconnect("Bad packet")
				return
			}
		case <-tick.C:
			if !p.locked("tick", p.tick) {
				return
			}
		case <-ka.C:
			timedOut := false
			if !p.locked("keep-alive", func() {
				limit := keepAliveTimeout
				if p.packLoading() {
					// The client answers nothing while it loads a resource pack (a big pack on a
					// slow machine or a profiled one: a minute and more).
					limit = 5 * time.Minute
				}
				if p.keepAlive != 0 && time.Since(p.keepAliveAt) > limit {
					timedOut = true
					return
				}
				if p.keepAlive == 0 {
					p.keepAlive, p.keepAliveAt = time.Now().UnixNano(), time.Now()
					p.sendKeepAlive(p.keepAlive)
				}
			}) {
				return
			}
			if timedOut {
				p.log.Info("keep-alive timed out")
				p.java.Disconnect("Timed out")
				return
			}
		}
	}
}

// locked runs f with p.mu held. A panic in f is logged, p.mu released, the player disconnected
// (only this player: the process and everyone else carry on) and false returned.
func (p *Player) locked(what string, f func()) (ok bool) {
	p.mu.Lock()
	defer func() {
		if r := recover(); r != nil {
			p.mu.Unlock()
			p.log.Error("panic", "in", what, "panic", r, "stack", string(debug.Stack()))
			p.internalError()
			ok = false
			return
		}
		p.mu.Unlock()
	}()
	f()
	return true
}

func (p *Player) keepAliveAnswered(body []byte) {
	id := wire.NewReader(body).Int64()
	p.mu.Lock()
	if id == p.keepAlive {
		p.keepAlive = 0
		p.ping.java = time.Since(p.keepAliveAt) // the Java leg of /ping (ping.go)
	}
	p.mu.Unlock()
}

// handleJava handles one Java packet. p.mu is held.
func (p *Player) handleJava(pk javaPacket) error {
	if pk.id < 0 {
		return p.handleLegacyJava(pk.legacyID, pk.body)
	}
	return p.dispatchJava(pk.id, pk.body)
}

// tick runs 20 times a second with p.mu held.
func (p *Player) tick() {
	p.sendChunkBatch()
	if p.rem != nil {
		p.releaseTeleport()
		p.movementTick()
	}
	for _, f := range tickHooks {
		f(p)
	}
}

// tickHooks run every tick with p.mu held (entities, windows... register theirs from init).
var tickHooks []func(p *Player)

// OnTick registers f to run every tick. Only call it from init.
func OnTick(f func(p *Player)) { tickHooks = append(tickHooks, f) }

// resetHooks run when the translator state is reset (a new connection or dimension), with p.mu
// held: forget per-connection state there. newConn is false for a dimension change.
var resetHooks []func(p *Player, newConn bool)

// OnReset registers f to run when the player's per-connection state is reset.
func OnReset(f func(p *Player, newConn bool)) { resetHooks = append(resetHooks, f) }

// errNotConnected is for actions that need a Bedrock server.
var errNotConnected = errors.New("not connected to a server")

// javaAddress is where a Java player connected from: the address a Velocity proxy forwarded, or
// the connection's own.
func javaAddress(jp *jserver.Player) string {
	if jp.ForwardedIP != "" {
		return jp.ForwardedIP
	}
	return jp.Conn.NetConn().RemoteAddr().String()
}
