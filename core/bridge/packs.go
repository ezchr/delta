package bridge

import (
	"bytes"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"delta/core/internal/blocks"
	"github.com/ezchr/delta/bedrockpack/javapack"

	jitem "github.com/ezchr/go-mcjava/item"
	"github.com/ezchr/go-mcjava/latest"
	"github.com/google/uuid"
	"github.com/sandertv/gophertunnel/minecraft"
	"github.com/sandertv/gophertunnel/minecraft/protocol"
	"github.com/sandertv/gophertunnel/minecraft/protocol/packet"
	"github.com/sandertv/gophertunnel/minecraft/resource"
)

// Resource packs: the Bedrock server's packs are downloaded (gophertunnel's ResourcePackChunkRequest
// flow, cached on disk by UUID + version), decrypted and converted to one Java pack
// (bedrockpack/javapack), which the Java client gets with resource_pack_push from a small HTTP
// server. Custom items get the pack's item models (item_model component, items.go), custom
// blocks spare Java states (the palette), custom entities item_display models
// (entities_custom.go).
//
// Settings (Config.Options, or JB_<KEY> in the environment):
//
//	packs          "off" to not convert and offer the server's packs (default on)
//	pack_dir       cache directory (default <data dir>/packs: bedrock/ downloads, java/ built packs)
//	pack_cache_mb  cache size limit, oldest files go first (default 512)
//	pack_max_mb    packs bigger than this are not downloaded (default: no limit)
//	pack_listen    an HTTP address of its own for the Java clients' pack downloads (default: none,
//	               the Java port serves them, see service/portmux.go)
//	form_icons     "off": no font of form button pictures in the converted pack (forms.go)
//	pack_url       public base URL of the downloads (default: the address the player joined with,
//	               and the Java port, or pack_listen's port)
//
// The download address has to be one the player's machine reaches: see (*Player).packURL.

type packConfig struct {
	on        bool
	dir       string
	limit     int64
	listen    string // "" = the Java port serves the packs
	url       string // "" = made for each player from the address they joined with
	port      string // pack_listen's port, once it listens
	proxied   bool   // Java players come through a proxy (Velocity): the Java port is not public
	maxPack   uint64
	whyNot    string
	startOnce sync.Once
	startErr  error
	srv       *http.Server
}

var packCfgMu sync.Mutex
var packCfgCur *packConfig

// packCfg is the pack configuration of the running bridge (made from cfg on first use).
func packCfg() *packConfig {
	packCfgMu.Lock()
	defer packCfgMu.Unlock()
	if packCfgCur != nil {
		return packCfgCur
	}
	dir := option("pack_dir", "")
	if dir == "" && cfg.DataDir != "" {
		dir = filepath.Join(cfg.DataDir, "packs")
	}
	c := &packConfig{dir: dir, limit: 512 << 20,
		listen: option("pack_listen", ""), url: strings.TrimSuffix(option("pack_url", ""), "/"),
		proxied: option("velocity_secret", "") != "" || option("velocity_secret_file", "") != ""}
	if n, err := strconv.Atoi(option("pack_cache_mb", "")); err == nil && n > 0 {
		c.limit = int64(n) << 20
	}
	if n, err := strconv.Atoi(option("pack_max_mb", "")); err == nil && n > 0 {
		c.maxPack = uint64(n) << 20
	}
	switch {
	case strings.EqualFold(option("packs", "on"), "off"):
		c.whyNot = "packs are off"
	case c.dir == "":
		c.whyNot = "no data directory"
	default:
		c.on = true
	}
	packCfgCur = c
	return c
}

// resetPackConfig forgets the configuration (a new Run).
func resetPackConfig() {
	packCfgMu.Lock()
	packCfgCur = nil
	packCfgMu.Unlock()
}

// stopPackServer closes the pack HTTP server if it runs.
func stopPackServer() {
	packCfgMu.Lock()
	c := packCfgCur
	packCfgMu.Unlock()
	if c != nil && c.srv != nil {
		_ = c.srv.Close()
	}
}

// packsOn reports whether packs are downloaded and converted (and starts the HTTP server).
func packsOn() bool {
	c := packCfg()
	if !c.on {
		return false
	}
	c.startOnce.Do(func() { c.startErr = startPackServer(c) })
	return c.startErr == nil
}

// packSizes are the sizes ResourcePacksInfo gave, by "uuid_version" (DownloadResourcePack is
// not told them).
var packSizes sync.Map

// packDownload is the Dialer's DownloadResourcePack.
func packDownload(id uuid.UUID, version string, _, _ int) bool {
	if !packsOn() {
		return false
	}
	// The limit is for downloads: a pack in the server's own folders is read from there, whatever
	// its size.
	if serverHasPack(id, version) {
		return true
	}
	if v, ok := packSizes.Load(id.String() + "_" + version); ok && packCfg().maxPack > 0 && v.(uint64) > packCfg().maxPack {
		cfg.Log.Warn("resource pack too big to download and not in the server's folders: Java players do not get it (pack_max_mb raises the limit)",
			"uuid", id, "version", version, "bytes", v, "max", packCfg().maxPack)
		return false
	}
	return true
}

// packCache is the Dialer's ResourcePackCache (nil without packs).
func packCache() minecraft.ResourcePackCache {
	if !packsOn() {
		return nil
	}
	return serverPackCache(minecraft.DirResourcePackCache{Dir: filepath.Join(packCfg().dir, "bedrock")})
}

// packsInfo is what a connection's ResourcePacksInfo and ResourcePackStack said
// (gophertunnel answers them itself; minecraft.ReceiveHook sees them first).
type packsInfo struct {
	at       time.Time
	required bool
	stack    []string // texture pack UUIDs in stack order (first: on top)
}

var connPacks sync.Map // *minecraft.Conn -> *packsInfo

func init() {
	prev := minecraft.ReceiveHook
	minecraft.ReceiveHook = func(conn *minecraft.Conn, id uint32, payload []byte) {
		if prev != nil {
			prev(conn, id, payload)
		}
		if id != packet.IDResourcePacksInfo && id != packet.IDResourcePackStack {
			return
		}
		func() {
			defer func() { _ = recover() }()
			v, loaded := connPacks.LoadOrStore(conn, &packsInfo{at: time.Now()})
			info := v.(*packsInfo)
			if !loaded {
				// Infos of dials that failed before javaPackFor took them.
				connPacks.Range(func(k, v any) bool {
					if time.Since(v.(*packsInfo).at) > 5*time.Minute {
						connPacks.Delete(k)
					}
					return true
				})
			}
			r := protocol.NewReader(bytes.NewReader(payload), 0, false)
			if id == packet.IDResourcePacksInfo {
				var pk packet.ResourcePacksInfo
				pk.Marshal(r)
				info.required = pk.ResourcePackRequired
				for _, tp := range pk.TexturePacks {
					packSizes.Store(tp.UUID.String()+"_"+tp.Version, tp.Size)
				}
				return
			}
			var pk packet.ResourcePackStack
			pk.Marshal(r)
			info.stack = info.stack[:0]
			for _, s := range pk.TexturePacks {
				info.stack = append(info.stack, s.UUID)
			}
		}()
	}
	OnTick(packsTick)
	OnJava(latest.ServerboundPlayResourcePack, func(p *Player, r *wireReader) error {
		id := r.UUID()
		status := r.VarInt()
		if r.Err != nil {
			return r.Err
		}
		p.packStatus(uuid.UUID(id), status)
		return nil
	})
}

// javaPack is a converted pack as one connection uses it.
type javaPack struct {
	*packBuild
	required bool
	menu     string // the menu size its screens are made for (javapack.MenuSmall, MenuOriginal)
	// resized converts the same packs for the other menu size (nil: the conversion failed).
	resized func(menu string) *packBuild
}

// packBuild is one conversion, shared by the connections whose server sends the same packs and
// definitions.
type packBuild struct {
	res   *javapack.Result // Zip dropped once it is on disk
	sha   string
	id    uuid.UUID
	slots []javapack.Slot
	state []uint32 // Java state of each slot
	took  time.Duration
}

var (
	buildMu sync.Mutex
	builds  = map[string]*packBuild{} // conversion key -> build
	// buildLocks serialise conversions of the same key (several players joining at once).
	buildLocks = map[string]*sync.Mutex{}
)

// javaPackFor converts the packs conn downloaded and gives the palette's custom blocks their
// Java states. It runs without p.mu (dialRemote). nil: nothing to send.
func (p *Player) javaPackFor(conn *minecraft.Conn, gd minecraft.GameData, pal *blocks.Palette) *javaPack {
	var info packsInfo
	if v, ok := connPacks.LoadAndDelete(conn); ok {
		info = *v.(*packsInfo)
	}
	if !packsOn() {
		return nil
	}
	packs := conn.ResourcePacks()
	if len(packs) == 0 {
		return nil
	}
	p.mu.Lock()
	menu := p.settings().menu()
	p.mu.Unlock()
	slots, state := freeSlots(pal) // before the custom blocks take theirs
	convert := func(menu string) *packBuild {
		return buildJavaPack(p.log, packs, info.stack, gd.Items, gd.CustomBlocks, slots, state, menu)
	}
	b := convert(menu)
	if b == nil {
		return nil
	}
	rememberPacks(packs, info.stack, gd) // packwarm.go: converted again at the next start
	p.hudMarkers, p.hudPanels = b.res.HudMarkers, b.res.HudPanels
	p.hudSlots = b.res.HudSlots
	p.hudView = b.res.HudView()
	go p.hudView.Shown(javapack.HudTitle, "") // built ahead, not at the first title
	p.sideMarkers = b.res.SideMarkers
	p.formScreens = b.res.FormScreens
	p.packEffects = b.res.Particles
	if b.res.Empty() {
		return nil
	}
	for name, slot := range b.res.Blocks {
		if blocks.SkullSkin(name) != "" {
			continue // a real player head (skulls.go)
		}
		pal.SetCustomJava(name, b.state[slot], b.slots[slot].Solid)
	}
	return &javaPack{packBuild: b, required: info.required, menu: menu, resized: convert}
}

// resizePack gives the player the pack of the menu size they chose: a client keeps every picture of
// its pack decoded, so a pack has the pictures of one size only. p.mu is held.
func (p *Player) resizePack() {
	rem, menu := p.rem, p.settings().menu()
	if rem == nil || rem.jpack == nil || rem.jpack.menu == menu || rem.jpack.res.Draw == nil || rem.jpack.resized == nil {
		return
	}
	old := rem.jpack
	p.BridgeMessage("§7Loading the menus in that size...")
	goSafe("menu size", func() {
		b := old.resized(menu)
		p.mu.Lock()
		defer p.mu.Unlock()
		if b == nil || b.res.Empty() || p.rem != rem || rem.jpack != old || p.settings().menu() != menu {
			return
		}
		rem.jpack = &javaPack{packBuild: b, required: old.required, menu: menu, resized: old.resized} // packsTick sends it
	}, nil)
}

// menuSmallNow reports whether screens are drawn small: as the pack the client has was made.
func (p *Player) menuSmallNow() bool {
	if p.rem != nil && p.rem.jpack != nil {
		return p.rem.jpack.menu != javapack.MenuOriginal
	}
	return p.settings().menuSmall()
}

// maxHurtModels is the most custom mobs that get a second, red set of models for the hurt flash
// (javapack.Input.Hurtable): it doubles the models a client loads, so the packs with hundreds of mobs
// keep the tint, which costs nothing but turns blue mobs nearly black.
const maxHurtModels = 250

// entityFiles is how many client entity files the packs have.
func entityFiles(packs []*javapack.Source) int {
	n := 0
	for _, s := range packs {
		n += len(s.Files("entity/"))
	}
	return n
}

// convertSafe is javapack.Convert with a panic (a pack shaped in a way the converter did not
// expect) turned into an error: the player then joins without the pack instead of not at all.
func convertSafe(in *javapack.Input) (res *javapack.Result, err error) {
	defer func() {
		if r := recover(); r != nil {
			res, err = nil, fmt.Errorf("panic: %v", r)
		}
	}()
	return javapack.Convert(in)
}

// packURL is the address this player's client downloads the pack sha from, "" when there is none
// it could reach.
//
//   - pack_url set: that.
//   - pack_listen set: the host the player joined with and that listener's port.
//   - neither: the host and port the player joined with, since the Java port serves packs too.
//     Through a proxy that address is the proxy's, which does not: no pack, and a warning that
//     says what to set.
func (p *Player) packURL(sha string) string {
	c := packCfg()
	if c.url != "" {
		return c.url + "/" + sha + ".zip"
	}
	host, port := joinedAddress(p.jp.Address, p.jp.Port, p.jp.Conn.NetConn().LocalAddr())
	if c.port != "" {
		port = c.port
	} else if c.proxied {
		proxyWarn.Do(func() {
			cfg.Log.Warn("Java players come through a proxy, so they cannot download the resource pack from the Java port. " +
				"Open a port for it: set [packs] listen (for example \"0.0.0.0:8080\"), and url if the public address differs.")
		})
		return ""
	}
	if host == "" || port == "" {
		return ""
	}
	return "http://" + net.JoinHostPort(host, port) + "/" + sha + ".zip"
}

var proxyWarn sync.Once

// joinedAddress is the host and port a client connected to: what its handshake says, cleaned of
// what mod loaders and SRV records add, else the connection's own local address.
func joinedAddress(host string, port uint16, local net.Addr) (string, string) {
	if i := strings.IndexByte(host, 0); i >= 0 {
		host = host[:i] // Forge appends "\x00FML..."
	}
	host = strings.TrimSuffix(strings.TrimSpace(host), ".") // an SRV target ends with a dot
	ok := host != ""
	for _, ch := range host {
		if !(ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z' || ch >= '0' && ch <= '9' || ch == '.' || ch == '-' || ch == ':' || ch == '_') {
			ok = false
		}
	}
	lhost, lport := "", ""
	if local != nil {
		lhost, lport, _ = net.SplitHostPort(local.String())
	}
	if !ok {
		host = lhost
	}
	if port == 0 {
		return host, lport
	}
	return host, strconv.Itoa(int(port))
}

// freeSlots are the Java states custom blocks may be drawn on: javapack's candidates the
// palette's block mapping does not use, with their Java state ids.
func freeSlots(pal *blocks.Palette) ([]javapack.Slot, []uint32) {
	used := map[uint32]bool{}
	pal.JavaStates(func(j uint32) { used[j] = true })
	var slots []javapack.Slot
	var state []uint32
	for _, s := range javapack.Candidates() {
		jb := blocks.JavaBlockNamed(s.Block)
		if jb == nil {
			continue
		}
		st, ok := jb.Default, true
		for k, v := range s.State {
			if st, ok = jb.With(st, k, v); !ok {
				break
			}
		}
		if !ok || used[st] {
			continue
		}
		slots = append(slots, s)
		state = append(state, st)
	}
	return slots, state
}

// packLang is the bridge's lang with the keys of every converted pack that vanilla does not
// have (copy on write: translate reads it without a lock).
var (
	packLang   atomic.Pointer[map[string]string]
	packLangMu sync.Mutex
)

// currentLang is the lang translate uses.
func currentLang() map[string]string {
	if m := packLang.Load(); m != nil {
		return *m
	}
	return lang
}

func addPackLang(keys map[string]string) {
	langOnce.Do(loadLang)
	packLangMu.Lock()
	defer packLangMu.Unlock()
	base := currentLang()
	var m map[string]string
	for k, v := range keys {
		if _, ok := base[k]; ok {
			continue
		}
		if m == nil {
			m = maps.Clone(base)
		}
		m[k] = v
	}
	if m != nil {
		packLang.Store(&m)
	}
}

// packState is the Java client's pack (p.mu).
type packState struct {
	sent *javaPack // pushed last (nil: none)
	url  string    // where the client was told to download it
	// heldForms are server forms that came while the pack prompt was up, shown after it
	// (showForm); pushedAt is when the prompt was sent.
	heldForms []*packet.ModalFormRequest
	pushedAt  time.Time
	status    int32 // the client's last answer for it (-1: none yet)
	failed    bool  // declined or failed: item models are not used
	// ents are the custom entities shown with a model, by runtime id (entities_custom.go).
	ents map[uint64]*modelEntity
	// animTicks counts ticks for the animation steps; animRankNow: choose the mobs to animate at
	// the next tick (entities_anim.go).
	animTicks   uint64
	animRankNow bool
	animBundles int // open packet bundles (animBundle)
	// fxTicks counts ticks for hurt flashes; aimed is the custom mob under the crosshair, by
	// runtime id (entities_modelfx.go).
	fxTicks uint64
	aimed   uint64
}

// Java resource_pack statuses.
const (
	packLoaded       = 0
	packDeclined     = 1
	packFailedDL     = 2
	packAccepted     = 3
	packDownloaded   = 4
	packInvalidURL   = 5
	packFailedReload = 6
	packDiscarded    = 7
)

// packPromptTimeout is how long forms wait for the player's answer to the pack prompt.
const packPromptTimeout = 2 * time.Minute

// packLoading reports whether the client is taking the server's pack: at the prompt, downloading
// it or loading it (it answers no keep-alive while it loads). p.mu is held.
func (p *Player) packLoading() bool {
	if p.packs.sent == nil || p.packs.failed || p.packs.url == "" {
		return false
	}
	switch p.packs.status {
	case -1, packAccepted, packDownloaded:
		return true
	}
	return false
}

// packPending reports whether the client is about to get the pack prompt or has not finished
// answering it (yes, then the download and the reload). p.mu is held.
func (p *Player) packPending() bool {
	if p.rem == nil || p.rem.jpack == nil {
		return false
	}
	if p.packs.sent == nil || p.packs.sent.sha != p.rem.jpack.sha {
		return true // packsTick pushes it on the next tick
	}
	if p.packs.failed || p.packs.url == "" {
		return false
	}
	switch p.packs.status {
	case -1, packAccepted, packDownloaded:
		return time.Since(p.packs.pushedAt) < packPromptTimeout
	}
	return false
}

// showHeldForms shows the forms that waited for the pack prompt. p.mu is held.
func (p *Player) showHeldForms() {
	held := p.packs.heldForms
	p.packs.heldForms = nil
	for _, pk := range held {
		p.showForm(pk)
	}
}

// serverPackID names the pack of every Delta server the same, whatever is in it. A Java client
// that stays connected while the server restarts (behind a proxy it goes to another server and
// back) still has the pack it was sent before; pushing the new one under the same id replaces it.
// With an id per content the old pack stayed under the new one, and a font in both broke.
var serverPackID = uuid.NewSHA1(uuid.NameSpaceURL, []byte(ProductName+"-pack"))

// packsTick pushes the current server's pack when it differs from the client's: a new server
// pops the old pack first. In the waiting area the client keeps what it has.
func packsTick(p *Player) {
	if p.rem == nil {
		return
	}
	want := p.rem.jpack
	cur := p.packs.sent
	if want == cur || (want != nil && cur != nil && want.sha == cur.sha) {
		p.packs.sent = want
		if len(p.packs.heldForms) > 0 && !p.packPending() {
			p.showHeldForms()
		}
		return
	}
	if cur != nil {
		w := p.pk()
		w.Bool(true)
		w.UUID(cur.id)
		p.send(latest.ClientboundPlayResourcePackPop, w)
	}
	p.packs.sent, p.packs.status, p.packs.failed = want, -1, false
	if want == nil {
		return
	}
	url := p.packURL(want.sha)
	if url == "" {
		p.packs.failed = true // nothing to download it from: items and blocks stay plain
		p.overlayPackAnswered()
		return
	}
	p.packs.url, p.packs.pushedAt = url, time.Now()
	touchJavaPack(want.sha)
	w := p.pk()
	w.UUID(want.id)
	w.String(url)
	w.String(want.sha)
	w.Bool(want.required)
	w.Bool(true)
	if want.required {
		writeText(w, "§e"+targetName(p.rem.target)+"§r needs its resource pack (custom items, blocks and mobs).")
	} else {
		writeText(w, "§e"+targetName(p.rem.target)+"§r has a resource pack with custom items, blocks and mobs.")
	}
	p.send(latest.ClientboundPlayResourcePackPush, w)
	p.log.Info("sent resource pack", "url", url, "required", want.required)
}

// packStatus handles the client's resource_pack answer. p.mu is held.
func (p *Player) packStatus(id uuid.UUID, status int32) {
	cur := p.packs.sent
	if cur == nil || cur.id != id {
		return
	}
	p.packs.status = status
	defer func() {
		if !p.packPending() {
			p.showHeldForms()
			p.overlayPackAnswered()
		}
	}()
	switch status {
	case packLoaded:
		p.log.Info("java client loaded the resource pack")
	case packDeclined:
		p.packs.failed = true
		p.log.Info("java client declined the resource pack", "required", cur.required)
	case packFailedDL, packInvalidURL, packFailedReload, packDiscarded:
		p.packs.failed = true
		p.log.Warn("java client could not use the resource pack", "status", status, "url", p.packs.url)
		p.BridgeMessage("§cYour client could not load the server's resource pack: custom items, blocks and mobs look plain.")
	}
}

// packFor is the pack the player's current server's items and entities are drawn with (nil:
// none, or the client refused it). p.mu is held.
func (p *Player) packFor() *javaPack {
	if p.rem == nil || p.rem.jpack == nil || (p.packs.sent == p.rem.jpack && p.packs.failed) {
		return nil
	}
	return p.rem.jpack
}

// packItem gives a custom item (items.go: shown as paper) the name from the server lang and
// the converted pack model. p.mu is held.
func (p *Player) packItem(name string, js *jitem.Stack) {
	if p.rem == nil || p.rem.jpack == nil {
		return
	}
	res := p.rem.jpack.res
	if n, ok := res.ItemNames[name]; ok {
		var extra []jitem.Text
		js.ItemName, extra = itemNameLines(n)
		if len(extra) > 0 {
			js.Lore = append(extra, js.Lore...)
			js.Add(jitem.CompLore)
		}
	}
	jp := p.packFor()
	if jp != nil {
		if m, ok := res.ItemModels[name]; ok {
			js.ItemModel = m
			js.Add(jitem.CompItemModel)
		}
	}
	if eq, ok := res.ItemEquip[name]; ok {
		// Worn add-on armour: the slot it goes in (Java's armour slots take it) and the equipment
		// asset that draws it on the body instead of the item on the head.
		e := &jitem.Equippable{Slot: javaEquipSlot[eq.Slot]}
		if jp != nil {
			e.Model = eq.Asset
		}
		js.Equippable = e
		js.Add(jitem.CompEquippable)
	}
}

// javaEquipSlot maps javapack's armour slots to Java's equipment slots.
var javaEquipSlot = map[string]int32{
	"head": jitem.EquipSlotHead, "chest": jitem.EquipSlotChest, "legs": jitem.EquipSlotLegs, "feet": jitem.EquipSlotFeet,
}

// The pack HTTP server serves /<sha1>.zip from <pack_dir>/java and nothing else.

var packFile = regexp.MustCompile(`^/([0-9a-f]{40})(\.zip)?$`)

func startPackServer(c *packConfig) error {
	if err := os.MkdirAll(filepath.Join(c.dir, "java"), 0o755); err != nil {
		cfg.Log.Warn("resource packs off: cache directory", "err", err)
		return err
	}
	if c.listen == "" {
		where := "the Java port, at the address each player joined with"
		if c.url != "" {
			where = c.url
		}
		cfg.Log.Info("resource packs for Java players", "download", where, "dir", c.dir)
		prunePacks(cfg.Log)
		return nil
	}
	l, err := net.Listen("tcp", c.listen)
	if err != nil {
		cfg.Log.Warn("resource packs off: pack server", "addr", c.listen, "err", err)
		return err
	}
	host, port, _ := net.SplitHostPort(l.Addr().String())
	c.port = port
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() && c.url == "" {
		cfg.Log.Warn("the pack server listens on this machine only: players elsewhere cannot download the resource pack. "+
			"Use 0.0.0.0 in [packs] listen, or give the public address in url", "listen", l.Addr().String())
	}
	srv := &http.Server{
		Handler:           http.HandlerFunc(servePack),
		ReadHeaderTimeout: 10 * time.Second,
		WriteTimeout:      10 * time.Minute,
	}
	c.srv = srv
	goSafe("pack server", func() { _ = srv.Serve(l) }, nil)
	where := "the address each player joined with, port " + port
	if c.url != "" {
		where = c.url
	}
	cfg.Log.Info("resource pack server", "listen", l.Addr().String(), "download", where, "dir", c.dir)
	prunePacks(cfg.Log)
	return nil
}

// PackHandler serves the converted packs: the Java port answers HTTP with it.
func PackHandler() http.Handler { return http.HandlerFunc(servePack) }

func servePack(w http.ResponseWriter, r *http.Request) {
	m := packFile.FindStringSubmatch(r.URL.Path)
	if m == nil || (r.Method != http.MethodGet && r.Method != http.MethodHead) {
		http.NotFound(w, r)
		return
	}
	f, err := os.Open(filepath.Join(packCfg().dir, "java", m[1]+".zip"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/zip")
	http.ServeContent(w, r, m[1]+".zip", st.ModTime(), f)
}

func javaPackPath(sha string) string { return filepath.Join(packCfg().dir, "java", sha+".zip") }

func storeJavaPack(sha string, zip []byte) error {
	dst := javaPackPath(sha)
	if _, err := os.Stat(dst); err == nil {
		touchJavaPack(sha)
		return nil
	}
	tmp := dst + ".tmp"
	if err := os.WriteFile(tmp, zip, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, dst)
}

// touchJavaPack marks a pack as used now (pruning removes the oldest files first).
func touchJavaPack(sha string) {
	now := time.Now()
	_ = os.Chtimes(javaPackPath(sha), now, now)
}

var pruneMu sync.Mutex

// prunePacks deletes the oldest cached files while the cache is over its limit.
func prunePacks(log *slog.Logger) {
	pruneMu.Lock()
	defer pruneMu.Unlock()
	c := packCfg()
	type file struct {
		path string
		size int64
		mod  time.Time
	}
	var files []file
	var total int64
	_ = filepath.WalkDir(c.dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		files = append(files, file{path, info.Size(), info.ModTime()})
		total += info.Size()
		return nil
	})
	if total <= c.limit {
		return
	}
	sort.Slice(files, func(i, j int) bool { return files[i].mod.Before(files[j].mod) })
	for _, f := range files {
		if total <= c.limit {
			break
		}
		if time.Since(f.mod) < 10*time.Minute {
			continue // in use by a login now
		}
		if err := os.Remove(f.path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			continue
		}
		total -= f.size
		log.Info("pruned resource pack cache", "file", f.path, "bytes", f.size)
	}
}

// buildJavaPack converts the server's packs for its items and blocks, or returns the build made
// before for the same input (in memory), with the drawn screens at one menu size. nil: the
// conversion failed.
func buildJavaPack(log *slog.Logger, packs []*resource.Pack, stack []string, items []protocol.ItemEntry, customBlocks []protocol.BlockEntry, slots []javapack.Slot, state []uint32, menu string) *packBuild {
	packs = slices.Clone(packs)
	// The key each was advertised with, then the one copy of each pack everyone shares: the
	// build reads that one, so it stays the one the next connection gets.
	keys := map[uuid.UUID]string{}
	for i, pk := range packs {
		keys[pk.UUID()] = pk.ContentKey()
		packs[i] = packShare.shared(pk)
	}
	// Later packs override earlier ones in a conversion; the stack lists the top pack first.
	rank := map[string]int{}
	for i, id := range stack {
		rank[id] = len(stack) - i
	}
	sort.SliceStable(packs, func(i, j int) bool { return rank[packs[i].UUID().String()] < rank[packs[j].UUID().String()] })

	ensureGameUI(packs)
	gameSrc, gameDir := gameUINow()
	in := &javapack.Input{MaxParts: animParts, FullParts: animFullMobs > 0, FormIcons: formIconsOn, DrawScreens: formDrawOn, GameUI: gameSrc, MenuSize: menu,
		JavaItem: func(id string) string { return javaItemName(id, 0, "") }}
	var names []string
	key := sha1.New()
	fmt.Fprintf(key, "v%d,%s|p%d,%v|i%v|d%v|g%s|m%s|", javapack.Version, converterBuild(), in.MaxParts, in.FullParts, in.FormIcons, in.DrawScreens, gameDir, menu)
	in.IconWants, in.PicWants = iconWants(menu), append(picWants(menu), hudWants()...)
	in.FineOffsets = strings.TrimSpace(option("drawn_offsets", "9")) == "18"
	fmt.Fprintf(key, "o%v|", in.FineOffsets)
	for _, pk := range packs {
		fmt.Fprintf(key, "%s_%s_%x|", pk.UUID(), pk.Version(), pk.Checksum()) // an edited pack may keep its version and size
		names = append(names, pk.Name())
	}
	for _, it := range items {
		if it.ComponentBased && !strings.HasPrefix(it.Name, "minecraft:") { // BDS lists vanilla items with components too
			in.Items = append(in.Items, javapack.Item{ID: it.Name, Data: it.Data})
			fmt.Fprintf(key, "i%s%v|", it.Name, it.Data)
		}
	}
	for _, b := range customBlocks {
		if strings.HasPrefix(b.Name, "minecraft:") {
			continue // vanilla data-driven blocks (BDS lists them): Java has them
		}
		in.Blocks = append(in.Blocks, javapack.Block{Name: b.Name, Props: b.Properties})
		fmt.Fprintf(key, "b%s%v|", b.Name, b.Properties)
	}
	in.Slots = slots
	fmt.Fprintf(key, "s%d", len(in.Slots))
	base := hex.EncodeToString(key.Sum(nil))
	fmt.Fprintf(key, "w%s|%s|", strings.Join(in.IconWants, ","), strings.Join(in.PicWants, ","))
	k := hex.EncodeToString(key.Sum(nil))
	read := func() []*javapack.Source {
		var srcs []*javapack.Source
		for _, pk := range packs {
			src, err := javapack.ReadSource(pk, int64(pk.Len()), pk.UUID().String(), pk.Version(), keys[pk.UUID()])
			if err != nil {
				log.Warn("resource pack unreadable", "pack", pk.Name(), "uuid", pk.UUID(), "err", err)
				continue
			}
			srcs = append(srcs, src)
		}
		return srcs
	}
	if b := keptPack(log, k, read, in.GameUI); b != nil {
		return b
	}
	// The same packs were converted before, without the picture sizes forms asked for since: that
	// one now, and the better one in the background for the next join.
	if old := lastBuild(base); old != "" && old != k {
		if b := keptPack(log, old, read, in.GameUI); b != nil {
			if _, busy := rebuilding.LoadOrStore(base, true); !busy {
				go func() {
					defer rebuilding.Delete(base)
					convertPack(log, base, k, in, state, names, read)
				}()
			}
			return b
		}
	}
	return convertPack(log, base, k, in, state, names, read)
}

// rebuilding are the conversions running in the background, by base key.
var rebuilding sync.Map

// buildLock is the lock conversions of key k take turns on.
func buildLock(k string) *sync.Mutex {
	buildMu.Lock()
	defer buildMu.Unlock()
	lk := buildLocks[k]
	if lk == nil {
		lk = &sync.Mutex{}
		buildLocks[k] = lk
	}
	return lk
}

// keptPack is the build of key k in memory or on disk, nil when there is none.
func keptPack(log *slog.Logger, k string, read func() []*javapack.Source, gameUI *javapack.Source) *packBuild {
	lk := buildLock(k)
	lk.Lock()
	defer lk.Unlock()
	buildMu.Lock()
	b := builds[k]
	buildMu.Unlock()
	if b != nil && !b.res.Empty() {
		if _, err := os.Stat(javaPackPath(b.sha)); err != nil {
			b = nil // pruned from the cache: made again, or clients have nothing to download
		}
	}
	if b == nil {
		b = loadBuild(k, func() ([]*javapack.Source, *javapack.Source) { return read(), gameUI })
		if b != nil {
			log.Info("resource packs: the converted pack kept from before", "sha1", b.sha)
			addPackLang(b.res.Lang)
			buildMu.Lock()
			builds[k] = b
			buildMu.Unlock()
		}
	}
	return b
}

// convertPack converts the packs for key k and keeps the build; nil: the conversion failed.
func convertPack(log *slog.Logger, base, k string, in *javapack.Input, state []uint32, names []string, read func() []*javapack.Source) *packBuild {
	lk := buildLock(k)
	lk.Lock()
	defer lk.Unlock()
	buildMu.Lock()
	b := builds[k] // made while this one waited
	buildMu.Unlock()
	if b != nil && !b.res.Empty() {
		if _, err := os.Stat(javaPackPath(b.sha)); err != nil {
			b = nil
		}
	}
	if b == nil {
		start := time.Now()
		in.Packs = read()
		if n := entityFiles(in.Packs); n <= maxHurtModels {
			in.Hurtable = func(string) bool { return true }
		} else {
			log.Info("many custom mobs: the hurt flash is a tint, not red models", "mobs", n)
		}
		in.Description = "Bedrock: " + strings.Join(names, ", ")
		if len(in.Description) > 200 {
			in.Description = in.Description[:200]
		}
		res, err := convertSafe(in)
		if err != nil {
			log.Warn("resource pack conversion failed", "err", err)
			return nil
		}
		res.HudMarkers, res.HudPanels = javapack.HudOf(in.Packs)
		res.HudSlots = javapack.HudSlotsOf(in.Packs)
		if ov := res.HudOverlay; ov != nil {
			// The panels the overlay draws where the pack has them are not sidebars.
			res.HudPanels = slices.DeleteFunc(res.HudPanels, func(m string) bool { return slices.Contains(ov.Panels, m) })
			for _, r := range ov.Report {
				log.Info("resource pack conversion: hud overlay", "what", r)
			}
			log.Info("the pack's HUD is drawn on Java", "elements", len(ov.Elems))
		}
		if res.Side != nil {
			log.Info("the pack's sidebar is drawn on Java")
		}
		res.FormScreens = javapack.FormScreensOf(in.Packs)
		if len(res.FormScreens) > 0 {
			log.Info("forms the pack draws as its own screens are shown as text", "screens", len(res.FormScreens))
		}
		if len(res.HudMarkers) > 0 {
			log.Info("titles that are data for the pack's own HUD are not shown", "markers", strings.Join(res.HudMarkers, ", "),
				"panels", strings.Join(res.HudPanels, ", "))
		}
		b = &packBuild{res: res, sha: res.SHA1, id: serverPackID,
			slots: in.Slots, state: state, took: time.Since(start)}
		if !res.Empty() {
			if err := storeJavaPack(res.SHA1, res.Zip); err != nil {
				log.Warn("could not store the java pack", "err", err)
				return nil
			}
		}
		st := res.Stats
		log.Info("converted resource packs", "packs", strings.Join(names, ", "), "sha1", res.SHA1, "bytes", len(res.Zip),
			"overrides", st.Overrides, "items", st.Items, "armour", st.Equipment, "held3d", st.Held, "blocks", st.Blocks, "entities", st.Entities, "standins", st.StandIns, "animated", st.Animated, "parts", st.Parts, "full_parts", st.FullParts, "lang", st.LangKeys, "form_icons", st.FormIcons, "icon_bytes", st.IconBytes, "glyphs", st.Glyphs, "particles", st.Particles,
			"took", b.took.Round(time.Millisecond))
		for _, m := range st.Missing {
			log.Info("resource pack conversion: not converted", "what", m)
		}
		res.Zip = nil
		old := lastBuild(base)
		keepBuild(k, b, in.GameUI, read) // packkeep.go
		rememberBuild(base, k)
		in.Packs = nil
		defer debug.FreeOSMemory() // a conversion takes many times what is kept of it
		addPackLang(res.Lang)
		buildMu.Lock()
		if old != "" && old != k {
			delete(builds, old) // replaced: connections that use it keep their pointer
			delete(buildLocks, old)
		}
		if len(builds) >= 64 {
			for old := range builds { // forget one: connections that use it keep their pointer
				delete(builds, old)
				delete(buildLocks, old)
				break
			}
		}
		builds[k] = b
		buildMu.Unlock()
		go prunePacks(log)
	}
	return b
}

// converterBuild is the build's source revision (with "+dirty" for a modified tree), part of a
// conversion's key: a new Delta never serves a pack an older converter made. Empty when the
// binary carries no revision (go test, go run): then javapack.Version alone tells.
var converterBuild = sync.OnceValue(func() string {
	bi, ok := debug.ReadBuildInfo()
	if !ok {
		return ""
	}
	var rev, dirty string
	for _, s := range bi.Settings {
		switch s.Key {
		case "vcs.revision":
			rev = s.Value
		case "vcs.modified":
			if s.Value == "true" {
				dirty = "+dirty"
			}
		}
	}
	if rev == "" {
		return ""
	}
	return rev + dirty
})
