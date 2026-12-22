// Package builtin is Delta built into Beacon: the Java listener runs in Beacon's process, and each
// Java player's Bedrock side is an in-memory connection (package inproc) that Beacon's relay takes
// like a Bedrock player's. Beacon logs the player in to its servers with its own forwarding, moves
// them between servers, and applies its commands, moderation and packs, as for Bedrock players.
//
// Beacon sets it up from beacon.toml ([delta] mode = "builtin"); the settings are the same as
// Delta's as a plugin ([plugins.delta]), with route = "local" added for a Java proxy in front.
package builtin

import (
	"errors"
	"fmt"
	"log/slog"
	"net"
	"slices"
	"strings"
	"sync"
	"time"

	"delta/core/bridge"
	"delta/core/host"
	"delta/core/inproc"
	"delta/core/service"

	"github.com/google/uuid"
)

// Backend is one of Beacon's servers.
type Backend struct {
	Name string
	// JavaNative: the server speaks Java itself (Crossfly, Paper): served through Delta only when the servers setting names it.
	JavaNative bool
	// JavaAddress is where Java players reach a java-native server (a Java transfer).
	JavaAddress string
}

// Options start the built-in Delta.
type Options struct {
	// Settings are the [delta] settings (Delta's plugin settings: listen, route, hosts...).
	Settings map[string]any
	Backends []Backend
	DataDir  string
	Version  string
	// Accept serves Beacon's end of a Java player's connection (it is called on its own
	// goroutine, with panics recovered).
	Accept func(c *inproc.Conn)
	// Log gets Delta's log lines.
	Log *slog.Logger
}

// Instance is the running built-in Delta.
type Instance struct {
	svc      host.Service
	r        *Router
	stop     chan struct{}
	stopOnce sync.Once
	// JavaProxied: Velocity forwarding is on (a Java proxy is in front).
	JavaProxied bool
	Listen      string
}

// running guards against two instances: the bridge's state is the process's.
var running sync.Mutex

// Start starts the Java listener. Only one Instance may run at a time.
func Start(o Options) (inst *Instance, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("delta panicked while starting: %v", r)
		}
	}()
	if o.Accept == nil {
		return nil, errors.New("no Accept")
	}
	if !running.TryLock() {
		return nil, errors.New("delta is already running in this process")
	}
	ok := false
	defer func() {
		if !ok {
			running.Unlock()
		}
	}()
	s, err := ParseSettings(o.Settings)
	if err != nil {
		return nil, err
	}
	log := o.Log
	if log == nil {
		log = slog.Default()
	}
	logs := host.LogQueue()
	logs.SetDebug(s.Debug)
	inst = &Instance{stop: make(chan struct{}), Listen: s.Listen}
	go pumpLogs(logs, log, inst.stop)
	r := &Router{s: s, log: func(level host.Level, f string, a ...any) { logs.Add(level, f, a...) }}
	r.SetBackends(o.Backends)
	inst.r = r
	inst.JavaProxied = s.JavaProxied()
	if inst.JavaProxied && !s.loopbackOnly() {
		logs.Add(host.Warn, "velocity forwarding is on but listen = %s is not a loopback address: only the proxy may reach Delta's port", s.Listen)
	}

	ln, err := s.listener()
	if err != nil {
		return nil, err
	}
	ns := bridge.DefaultNamespace()
	if v := s.Options["namespace_uuid"]; v != "" {
		if u, err := uuid.Parse(v); err == nil {
			ns = u
		}
	}
	bridge.HostHooks = bridge.Hooks{} // Beacon's relay is in the connection: no host calls
	bridge.InProcessJavaProxied = inst.JavaProxied
	bridge.InProcessAccept = o.Accept
	cfg := service.Config{Mode: "bridge", Listen: ln.Addr().String(), DataDir: o.DataDir, Debug: s.Debug,
		MOTD: s.MOTD, MaxPlayers: s.MaxPlayers, Options: s.Options}
	svc, err := service.StartBridge(cfg, logs, service.Overrides{
		Identity: bridge.InProcessIdentity{Namespace: ns},
		Route:    r.route,
		Listener: ln,
	})
	if err != nil {
		_ = ln.Close()
		return nil, err
	}
	inst.svc = svc
	ok = true
	logs.Add(host.Info, "Delta %s built into Beacon: Java players join on %s, route by %s, servers %s, velocity %v",
		o.Version, s.Listen, s.Route, strings.Join(r.Served(), ", "), inst.JavaProxied)
	return inst, nil
}

// SetBackends takes Beacon's new server list (beacon.toml reloaded).
func (i *Instance) SetBackends(list []Backend) { i.r.SetBackends(list) }

// Stop stops the listener and disconnects the Java players.
func (i *Instance) Stop(deadline time.Time) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("delta panicked while stopping: %v", r)
		}
	}()
	i.stopOnce.Do(func() {
		err = i.svc.Stop(deadline)
		bridge.InProcessAccept = nil
		time.Sleep(250 * time.Millisecond) // the last log lines
		close(i.stop)
		running.Unlock()
	})
	return err
}

func pumpLogs(logs *host.Logs, log *slog.Logger, stop chan struct{}) {
	t := time.NewTicker(200 * time.Millisecond)
	defer t.Stop()
	for {
		select {
		case <-stop:
			flush(logs, log)
			return
		case <-t.C:
			flush(logs, log)
		}
	}
}

func flush(logs *host.Logs, log *slog.Logger) {
	for _, rec := range logs.Drain() {
		switch rec.Level {
		case host.Debug:
			log.Debug(rec.Msg)
		case host.Warn:
			log.Warn(rec.Msg)
		case host.Error:
			log.Error(rec.Msg)
		default:
			log.Info(rec.Msg)
		}
	}
}

// Settings are the [delta] settings.
type Settings struct {
	Listen     string
	Route      string // "host", "port" or "local"
	Default    string
	Servers    []string          // empty: every server that is not java-native
	Hosts      map[string]string // typed address -> server (route = "host"; also the fallback of "local")
	Ports      map[string]int    // server -> port (route = "port")
	Locals     map[string]string // local IP the connection came in on -> server (route = "local")
	MOTD       string
	MaxPlayers int
	Debug      bool
	Options    map[string]string // core options (account_mode, view_distance, velocity_secret_file...)
}

// ParseSettings reads the settings table.
func ParseSettings(raw map[string]any) (Settings, error) {
	s := Settings{Listen: "0.0.0.0:25565", Route: "host", MOTD: "A Bedrock server", MaxPlayers: 100,
		Hosts: map[string]string{}, Ports: map[string]int{}, Locals: map[string]string{}, Options: map[string]string{}}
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
			switch n := v.(type) {
			case float64:
				s.MaxPlayers = int(n)
			case int64:
				s.MaxPlayers = int(n)
			case int:
				s.MaxPlayers = n
			}
		case "debug":
			s.Debug, _ = v.(bool)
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
		case "locals":
			m, _ := v.(map[string]any)
			for ip, b := range m {
				if net.ParseIP(ip) == nil {
					return s, fmt.Errorf("locals.%s: give an IP address", ip)
				}
				s.Locals[net.ParseIP(ip).String()] = fmt.Sprint(b)
			}
		case "ports":
			m, _ := v.(map[string]any)
			for b, p := range m {
				n, ok := toInt(p)
				if !ok || n < 1 || n > 65535 {
					return s, fmt.Errorf("ports.%s: give a port number", b)
				}
				s.Ports[b] = n
			}
		case "options":
			m, _ := v.(map[string]any)
			for o, x := range m {
				s.Options[o] = fmt.Sprint(x)
			}
		case "mode", "enabled", "sign-logins", "players", "commands", "connect":
			// Beacon's own keys
		default:
			s.Options[k] = fmt.Sprint(v)
		}
	}
	switch s.Route {
	case "host":
	case "port":
		if len(s.Ports) == 0 {
			return s, errors.New(`route = "port" needs a ports table, e.g. ports = { lobby = 25566 }`)
		}
	case "local":
		if len(s.Locals) == 0 {
			return s, errors.New(`route = "local" needs a locals table, e.g. locals = { "127.0.0.2" = "lobby" }`)
		}
	default:
		return s, fmt.Errorf(`route %q: use "host", "port" or "local"`, s.Route)
	}
	return s, nil
}

func toInt(v any) (int, bool) {
	switch n := v.(type) {
	case float64:
		return int(n), n == float64(int(n))
	case int64:
		return int(n), true
	case int:
		return n, true
	}
	return 0, false
}

// JavaProxied reports whether Velocity forwarding is configured.
func (s Settings) JavaProxied() bool {
	return strings.TrimSpace(s.Options["velocity_secret"]) != "" || strings.TrimSpace(s.Options["velocity_secret_file"]) != ""
}

func (s Settings) loopbackOnly() bool {
	h, _, err := net.SplitHostPort(s.Listen)
	if err != nil {
		return false
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

// listener opens the Java port(s): listen, plus one per ports entry for route = "port". For route
// = "local", listen on one port of 0.0.0.0 (or 127.0.0.1, which on Linux takes all of 127/8 only
// when bound to 0.0.0.0: the default for local is 0.0.0.0 with the port of listen).
func (s Settings) listener() (net.Listener, error) {
	if s.Route != "port" {
		return net.Listen("tcp", s.Listen)
	}
	bindHost, _, err := net.SplitHostPort(s.Listen)
	if err != nil {
		bindHost = s.Listen
	}
	m := &multiListener{conns: make(chan net.Conn), done: make(chan struct{})}
	names := make([]string, 0, len(s.Ports))
	for n := range s.Ports {
		names = append(names, n)
	}
	slices.Sort(names)
	for _, name := range names {
		ln, err := net.Listen("tcp", net.JoinHostPort(bindHost, fmt.Sprint(s.Ports[name])))
		if err != nil {
			m.Close()
			return nil, fmt.Errorf("port for %s: %w", name, err)
		}
		m.add(ln)
	}
	return m, nil
}

// Router picks a player's server.
type Router struct {
	s   Settings
	log func(host.Level, string, ...any)

	mu       sync.RWMutex
	backends map[string]Backend // served ones, by lower-case name
	order    []string
}

// SetBackends takes Beacon's server list.
func (r *Router) SetBackends(list []Backend) {
	served := map[string]Backend{}
	var order []string
	for _, b := range list {
		switch {
		case b.JavaNative && len(r.s.Servers) == 0:
			continue // speaks Java itself: Java players get a transfer to its java-address (named in servers: served here too)
		case len(r.s.Servers) > 0 && !slices.ContainsFunc(r.s.Servers, func(n string) bool { return strings.EqualFold(n, b.Name) }):
			continue
		}
		served[strings.ToLower(b.Name)] = b
		order = append(order, b.Name)
	}
	r.mu.Lock()
	r.backends, r.order = served, order
	r.mu.Unlock()
}

// Served are the servers Java players can join here.
func (r *Router) Served() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return slices.Clone(r.order)
}

var errNoServer = errors.New("There is no server for that address.")

// Route picks the server for a connection: its target is Beacon's relay in this process.
func (r *Router) route(hostname string, local net.Addr) (string, string, error) {
	name, err := r.Route(hostname, local)
	if err != nil {
		return "", "", err
	}
	return "beacon:" + name, name, nil
}

// Route picks the server's name for the typed address and the local address of the connection.
func (r *Router) Route(hostname string, local net.Addr) (string, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	name := ""
	a, _ := local.(*net.TCPAddr)
	switch r.s.Route {
	case "port":
		if a != nil {
			for b, p := range r.s.Ports {
				if p == a.Port {
					name = b
				}
			}
		}
	case "local":
		if a != nil {
			name = r.s.Locals[a.IP.String()]
		}
	}
	if name == "" && r.s.Route != "port" {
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
		return "", errNoServer
	}
	return b.Name, nil
}

// normalizeHost is the address as typed, without Forge's marker, a port or a final dot, lower-case.
// Velocity's legacy forwarding puts the player's data after a NUL too.
func normalizeHost(h string) string {
	h, _, _ = strings.Cut(h, "\x00")
	if hh, _, err := net.SplitHostPort(h); err == nil {
		h = hh
	}
	return strings.ToLower(strings.TrimSuffix(strings.TrimSpace(h), "."))
}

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
