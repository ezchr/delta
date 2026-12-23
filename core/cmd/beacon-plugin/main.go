// Command beacon-plugin is Delta as a Beacon plugin: Java players join the Bedrock servers behind
// Beacon, with nothing installed on those servers. Beacon starts it from its plugins folder
// (plugins/delta/plugin.toml) and it talks to Beacon over the plugin API (Beacon's
// docs/PLUGINS.md): it gets the server list from Beacon and has Beacon sign each Java player's
// login for the server they go to, so Beacon's forwarding keys stay in Beacon.
//
// One Java port (listen) serves every server: the player's server is picked by the address they
// typed (route = "host", the default: the hosts table, or the address's first label as the
// server's name, or default), or by the port they came in on (route = "port", the ports table).
// Servers marked java-native in beacon.toml (Crossfly) are left out, and so are those not in
// servers when that list is given.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/signal"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"delta/core/bridge"
	"delta/core/host"
	"delta/core/service"

	"github.com/google/uuid"
	"runtime/debug"
)

// version is set with -ldflags "-X main.version=...".
var version = "dev"

func main() {
	if len(os.Args) > 1 && (os.Args[1] == "-version" || os.Args[1] == "--version") {
		fmt.Println(version)
		return
	}
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "delta:", err)
		os.Exit(1)
	}
}

func run() error {
	addr, secret := os.Getenv("BEACON_PLUGIN_ADDR"), os.Getenv("BEACON_PLUGIN_SECRET")
	if addr == "" || secret == "" {
		return errors.New("this program is a Beacon plugin: put it in Beacon's plugins folder (see Delta's README, Running inside Beacon)")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	c, err := dialBeacon(addr)
	if err != nil {
		return err
	}
	hello, err := c.hello(secret, version)
	if err != nil {
		return err
	}
	logs := host.LogQueue()
	go pumpLogs(ctx, c, logs)

	if connect, _ := hello.Config["connect"].(string); strings.EqualFold(connect, "beacon") {
		return runThroughBeacon(ctx, stop, c, hello, addr, secret, logs)
	}
	settings, err := parseSettings(hello.Config)
	if err != nil {
		return err
	}
	logs.SetDebug(settings.Debug)
	r := &router{s: settings, log: func(level host.Level, f string, a ...any) { logs.Add(level, f, a...) }}
	r.setBackends(hello.Backends)
	link := &beaconLink{c: c, r: r, log: r.log,
		players:  hello.APIVersion >= 2 && slices.Contains(hello.Permissions, "players"),
		commands: hello.APIVersion >= 2 && slices.Contains(hello.Permissions, "commands"),
		proxied:  settings.javaProxied()}
	if !link.players {
		logs.Add(host.Warn, "Beacon does not give this plugin players (plugin API 2, permission players): Java players are not in /glist, and Beacon's bans, mutes and commands do not reach them once on")
	} else if !link.commands {
		logs.Add(host.Info, "no permission commands: Beacon's commands (/server, /glist, /ban...) go to the servers as typed")
	}
	bridge.HostHooks = link.hooks()
	c.onNotify = func(method string, params json.RawMessage) {
		if link.notified(method, params) {
			return
		}
		switch method {
		case "backends.changed":
			var p struct {
				Backends []backend `json:"backends"`
			}
			if json.Unmarshal(params, &p) == nil {
				r.setBackends(p.Backends)
			}
		case "shutdown":
			stop()
		}
	}
	go func() {
		<-c.closed
		stop() // Beacon went away: stop too (it starts us again)
	}()

	ln, err := settings.listener()
	if err != nil {
		return err
	}
	ns := bridge.DefaultNamespace()
	if v := settings.Options["namespace_uuid"]; v != "" {
		if u, err := uuid.Parse(v); err == nil {
			ns = u
		}
	}
	signer := func(ctx context.Context, req bridge.SignRequest) (bridge.SignResult, error) {
		var res bridge.SignResult
		err := c.call(ctx, "login.sign", map[string]any{
			"backend": req.Backend,
			"player": map[string]any{"xuid": req.XUID, "name": req.Name, "identity": req.Identity, "address": req.Address,
				"proxied": link.proxied},
			"identity_public_key": req.IdentityPublicKey,
			"claims":              req.Claims,
		}, &res)
		return res, beaconErr(err) // a refusal (ban, closed network) reaches the player as Beacon wrote it
	}
	cfg := service.Config{Mode: "bridge", Listen: ln.Addr().String(), DataDir: os.Getenv("BEACON_PLUGIN_DATA"),
		Debug: settings.Debug, MOTD: settings.MOTD, MaxPlayers: settings.MaxPlayers, Options: settings.Options}
	svc, err := service.StartBridge(cfg, logs, service.Overrides{
		Identity: bridge.SignedIdentity{Sign: signer, Namespace: ns, Unsigned: r.unsigned},
		Route:    r.route,
		Listener: ln,
	})
	if err != nil {
		_ = ln.Close()
		return err
	}
	logs.Add(host.Info, "Delta %s inside Beacon %s: Java players join on %s, route by %s, servers %s",
		version, hello.BeaconVersion, settings.Listen, settings.Route, strings.Join(r.served(), ", "))
	<-ctx.Done()
	logs.Add(host.Info, "stopping")
	err = svc.Stop(time.Now().Add(8 * time.Second))
	flushLogs(c, logs)
	return err
}

// pumpLogs sends the core's log lines to Beacon's log.
func pumpLogs(ctx context.Context, c *client, logs *host.Logs) {
	t := time.NewTicker(200 * time.Millisecond)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			flushLogs(c, logs)
		}
	}
}

func flushLogs(c *client, logs *host.Logs) {
	for _, rec := range logs.Drain() {
		level := "info"
		switch rec.Level {
		case host.Debug:
			level = "debug"
		case host.Warn:
			level = "warn"
		case host.Error:
			level = "error"
		}
		if err := c.notify("log", map[string]any{"level": level, "msg": rec.Msg}); err != nil {
			fmt.Fprintln(os.Stderr, rec.Level, rec.Msg) // Beacon logs our output too
		}
	}
}

// backend is one of Beacon's servers (plugin API: backends.list).
type backend struct {
	Name       string `json:"name"`
	Address    string `json:"address"`
	Transport  string `json:"transport"`
	Forwarding string `json:"forwarding"`
	JavaNative bool   `json:"java_native"`
	// JavaAddress is a java-native server's Java address (java-address): /server and /send
	// there transfer the Java player to it.
	JavaAddress string `json:"java_address"`
}

// target is the bridge's target for the backend: Beacon's logins are signed over NetherNet only
// (the client data and token rewrite happens in Delta's NetherNet dial).
func (b backend) target() (string, error) {
	switch b.Transport {
	case "", "nethernet":
		return "nethernet:" + b.Address, nil
	case "raknet", "tcp":
		if b.Forwarding == "endstone" {
			// Endstone forwarding needs a signed login, which Delta only rewrites on NetherNet: an
			// unsigned one would be refused, or worse, taken by a server with auth off.
			return "", fmt.Errorf("transport %s with forwarding endstone: Delta signs logins over NetherNet only", b.Transport)
		}
	}
	switch b.Transport {
	case "raknet":
		// No login rewrite on RakNet: only for servers that take unsigned logins (auth off).
		return b.Address, nil
	case "tcp":
		return "tcp:" + b.Address, nil
	}
	return "", fmt.Errorf("transport %s: Delta inside Beacon reaches servers over NetherNet only", b.Transport)
}

// settings are [plugins.delta] in beacon.toml.
type settings struct {
	Listen     string
	Route      string // "host" or "port"
	Default    string
	Servers    []string          // empty: every server that is not java-native; a java-native one named here is served too
	Hosts      map[string]string // address -> server (route = "host")
	Ports      map[string]int    // server -> port (route = "port")
	MOTD       string
	MaxPlayers int
	Debug      bool
	Options    map[string]string
}

func parseSettings(raw map[string]any) (settings, error) {
	s := settings{Listen: "0.0.0.0:25565", Route: "host", MOTD: "A Bedrock server", MaxPlayers: 100,
		Hosts: map[string]string{}, Ports: map[string]int{}, Options: map[string]string{}}
	for k, v := range raw {
		switch k {
		case "listen":
			s.Listen = fmt.Sprint(v)
		case "route":
			s.Route = strings.ToLower(fmt.Sprint(v))
		case "default":
			s.Default = fmt.Sprint(v)
		case "motd":
			s.MOTD = fmt.Sprint(v)
		case "max-players", "max_players":
			if n, ok := v.(float64); ok {
				s.MaxPlayers = int(n)
			}
		case "debug":
			s.Debug, _ = v.(bool)
		case "connect": // "servers", the default: Delta logs players in to the servers itself (relay.go)
		case "servers":
			list, _ := v.([]any)
			for _, x := range list {
				s.Servers = append(s.Servers, fmt.Sprint(x))
			}
		case "hosts":
			m, _ := v.(map[string]any)
			for h, b := range m {
				s.Hosts[normalizeHost(h)] = fmt.Sprint(b)
			}
		case "ports":
			m, _ := v.(map[string]any)
			for b, p := range m {
				n, ok := p.(float64)
				if !ok || n < 1 || n > 65535 {
					return s, fmt.Errorf("ports.%s: give a port number", b)
				}
				s.Ports[b] = int(n)
			}
		case "options":
			m, _ := v.(map[string]any)
			for o, x := range m {
				s.Options[o] = fmt.Sprint(x)
			}
		default:
			// Any other key is a core option (account_mode, view_distance, velocity_secret_file...).
			s.Options[k] = fmt.Sprint(v)
		}
	}
	switch s.Route {
	case "host":
	case "port":
		if len(s.Ports) == 0 {
			return s, errors.New(`route = "port" needs a ports table, e.g. ports = { lobby = 25566 }`)
		}
	default:
		return s, fmt.Errorf(`route %q: use "host" or "port"`, s.Route)
	}
	return s, nil
}

// javaProxied reports whether Velocity forwarding is configured (velocity_secret or
// velocity_secret_file).
func (s settings) javaProxied() bool {
	return strings.TrimSpace(s.Options["velocity_secret"]) != "" || strings.TrimSpace(s.Options["velocity_secret_file"]) != ""
}

// listener opens the Java port(s): listen, plus one per ports entry for route = "port".
func (s settings) listener() (net.Listener, error) {
	if s.Route != "port" {
		return net.Listen("tcp", s.Listen)
	}
	bindHost, _, err := net.SplitHostPort(s.Listen)
	if err != nil {
		bindHost = s.Listen
	}
	m := &multiListener{conns: make(chan net.Conn), done: make(chan struct{})}
	for _, name := range sortedKeys(s.Ports) {
		ln, err := net.Listen("tcp", net.JoinHostPort(bindHost, fmt.Sprint(s.Ports[name])))
		if err != nil {
			m.Close()
			return nil, fmt.Errorf("port for %s: %w", name, err)
		}
		m.add(ln)
	}
	return m, nil
}

// router picks a player's backend.
type router struct {
	s   settings
	log func(host.Level, string, ...any)

	mu       sync.RWMutex
	backends map[string]backend // served ones, by lower-case name
	order    []string
	all      []backend // every server Beacon has, served or not (moves to java-native ones)
}

func (r *router) setBackends(list []backend) {
	served := map[string]backend{}
	var order []string
	for _, b := range list {
		switch {
		case len(r.s.Servers) > 0 && !slices.ContainsFunc(r.s.Servers, func(n string) bool { return strings.EqualFold(n, b.Name) }):
			continue
		case b.JavaNative && len(r.s.Servers) == 0:
			r.log(host.Info, "server %s speaks Java itself (java-native): left to it", b.Name)
			continue
		case b.JavaNative:
			// Named in servers: served through Delta as well (a second Java route, e.g. to compare).
			r.log(host.Info, "server %s speaks Java itself but is in servers: served through Delta too", b.Name)
		}
		if _, err := b.target(); err != nil {
			r.log(host.Warn, "server %s is not served to Java players: %v", b.Name, err)
			continue
		}
		served[strings.ToLower(b.Name)] = b
		order = append(order, b.Name)
	}
	r.mu.Lock()
	r.backends, r.order, r.all = served, order, slices.Clone(list)
	r.mu.Unlock()
}

// unsigned reports whether a backend is reached without Beacon signing the login: RakNet ones.
// NetherNet and TCP logins carry Beacon's signature (a Crossfly server behind Beacon checks it).
func (r *router) unsigned(name string) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	b, ok := r.backends[strings.ToLower(name)]
	return ok && b.Transport == "raknet"
}

func (r *router) served() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return slices.Clone(r.order)
}

var errNoServer = errors.New("There is no server for that address.")

// route is bridge.Config.Route.
func (r *router) route(hostname string, local net.Addr) (string, string, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	name := ""
	if r.s.Route == "port" {
		if a, ok := local.(*net.TCPAddr); ok {
			for b, p := range r.s.Ports {
				if p == a.Port {
					name = b
				}
			}
		}
	} else {
		h := normalizeHost(hostname)
		if b, ok := r.s.Hosts[h]; ok {
			name = b
		} else if label, _, _ := strings.Cut(h, "."); label != "" {
			if _, ok := r.backends[label]; ok {
				name = label
			}
		}
	}
	if name == "" {
		name = r.s.Default
	}
	if name == "" && len(r.order) > 0 {
		name = r.order[0]
	}
	b, ok := r.backends[strings.ToLower(name)]
	if !ok {
		return "", "", errNoServer
	}
	t, err := b.target()
	return t, b.Name, err
}

// normalizeHost is the address as typed, without Forge's marker, a port or a final dot, lower-case.
func normalizeHost(h string) string {
	h, _, _ = strings.Cut(h, "\x00")
	if hh, _, err := net.SplitHostPort(h); err == nil {
		h = hh
	}
	return strings.ToLower(strings.TrimSuffix(strings.TrimSpace(h), "."))
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

// multiListener accepts on several listeners as one; each connection keeps its own LocalAddr.
type multiListener struct {
	lns   []net.Listener
	conns chan net.Conn
	done  chan struct{}
	once  sync.Once
}

func (m *multiListener) add(ln net.Listener) {
	m.lns = append(m.lns, ln)
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			select {
			case m.conns <- c:
			case <-m.done:
				_ = c.Close()
				return
			}
		}
	}()
}

func (m *multiListener) Accept() (net.Conn, error) {
	select {
	case c := <-m.conns:
		return c, nil
	case <-m.done:
		return nil, net.ErrClosed
	}
}

func (m *multiListener) Close() error {
	m.once.Do(func() {
		close(m.done)
		for _, ln := range m.lns {
			_ = ln.Close()
		}
	})
	return nil
}

func (m *multiListener) Addr() net.Addr {
	if len(m.lns) == 0 {
		return &net.TCPAddr{}
	}
	return m.lns[0].Addr()
}

// The process keeps the packs' screens in memory, which hardly change: without this Go lets the heap
// grow to twice their size before it cleans up.
func init() {
	if os.Getenv("GOGC") == "" {
		debug.SetGCPercent(40)
	}
}
