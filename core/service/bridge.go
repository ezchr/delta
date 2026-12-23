package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"strconv"
	"strings"
	"time"

	"delta/core/bridge"
	"delta/core/host"

	jserver "github.com/ezchr/go-mcjava/server"
	"github.com/google/uuid"
)

func init() { bridgeStarter = startBridge }

// bridgeService is the running bridge: the Java listener and bridge.Run.
type bridgeService struct {
	logs      *host.Logs
	l         *jserver.Listener
	done      chan struct{}
	secret    string // per-start trust secret the plugin reads with jb_call("identity_secret")
	namespace string
	endgate   bool // logins are signed for Endstone's [proxies.endgate]: no hook needed
}

func startBridge(cfg Config, logs *host.Logs) (host.Service, error) {
	return StartBridge(cfg, logs, Overrides{})
}

// Overrides are for a host that is not the Endstone plugin (cmd/beacon-plugin): what it sets
// replaces what the options would give.
type Overrides struct {
	// Identity makes the players' Bedrock logins (bridge.SignedIdentity inside Beacon).
	Identity bridge.IdentityProvider
	// Route picks each player's server (bridge.Config.Route).
	Route func(host string, local net.Addr) (target, backend string, err error)
	// Listener is the Java listener's socket; nil listens on cfg.Listen.
	Listener net.Listener
}

// StartBridge starts the bridge with o's overrides.
func StartBridge(cfg Config, logs *host.Logs, o Overrides) (host.Service, error) {
	log := slog.New(&logHandler{logs: logs})
	opt := func(k string) string { return cfg.Options[k] }
	view := 0 // the bridge's default
	if n, err := strconv.Atoi(opt("view_distance")); err == nil {
		view = n
	}
	motd := cfg.MOTD
	if motd == "" {
		motd = "A Bedrock server"
	}
	maxPlayers := cfg.MaxPlayers
	// Account mode (account_mode.go): "online" (premium, the default) verifies every Java login
	// with Mojang and gives a stable BDS identity via the hook; "hybrid" verifies only the names of
	// premium accounts (their owners keep their online identity) and lets other names in offline;
	// "offline" lets anyone join under any name (cracked/private servers) and is opt-in.
	acct := resolveAccountMode(opt)
	accountMode := acct.Mode
	if acct.Unknown != "" {
		log.Warn("unknown account_mode, using online", "value", acct.Unknown)
	}
	// Velocity modern forwarding: behind a Velocity proxy, the proxy verifies the Mojang
	// account and forwards the verified profile signed with a shared secret. When set, the Java
	// listener trusts that instead of doing its own online handshake (the listener must then be
	// reachable only by the proxy). The identity provider (the XUID hook) is unchanged.
	var veloSecret []byte
	if v := strings.TrimSpace(opt("velocity_secret")); v != "" {
		veloSecret = []byte(v)
	} else if f := strings.TrimSpace(opt("velocity_secret_file")); f != "" {
		if b, err := os.ReadFile(f); err == nil {
			veloSecret = []byte(strings.TrimSpace(string(b)))
		} else {
			log.Error("could not read velocity_secret_file", "file", f, "err", err)
		}
	}
	useHook := acct.Hook
	if acct.JavaAuth == javaAuthNone && len(veloSecret) == 0 {
		log.Warn("account_mode=offline: Java logins are NOT verified with Mojang - any player can join " +
			"under any name, including staff names and premium players' names. Use online (the default), or " +
			"hybrid to let cracked players in while premium names keep their identity.")
	}
	// Identity provider and the per-start trust secret the hook needs. Generated once per start
	// (so it changes on every reload); the plugin reads it with jb_call("identity_secret").
	var identity bridge.IdentityProvider = bridge.OfflineIdentity{}
	secret := ""
	namespaceStr := bridge.DefaultNamespace().String()
	if useHook {
		var err error
		if secret, err = bridge.NewSecret(); err != nil {
			return nil, fmt.Errorf("trust secret: %w", err)
		}
		ns := bridge.DefaultNamespace()
		if v := strings.TrimSpace(opt("namespace_uuid")); v != "" {
			if u, err := uuid.Parse(v); err == nil {
				ns = u
			} else {
				log.Warn("namespace_uuid is not a valid UUID, using the default", "value", v)
			}
		}
		identity = bridge.OnlineIdentity{Secret: secret, Namespace: ns}
		namespaceStr = ns.String()
	}
	// Endstone's [proxies.endgate] (endstone.toml): BDS accepts only logins signed with the
	// forwarding key, so Java players' logins are signed with it (bridge/endgate.go) and carry
	// the same derived XUID as the hook gives; the hook is then not needed.
	endgate := false
	endgateFile := strings.TrimSpace(opt("endgate_key_file"))
	endgateOn := strings.EqualFold(strings.TrimSpace(opt("endgate")), "true")
	switch {
	case endgateFile != "":
		key, err := bridge.LoadEndgateKey(endgateFile)
		if err != nil {
			log.Error("could not read endgate_key_file: Java players cannot join this server until it is fixed", "file", endgateFile, "err", err)
		} else {
			ns := bridge.DefaultNamespace()
			if v := strings.TrimSpace(opt("namespace_uuid")); v != "" {
				if u, err := uuid.Parse(v); err == nil {
					ns = u
				}
			}
			identity = bridge.EndgateIdentity{Key: key, Namespace: ns}
			secret, namespaceStr, endgate, useHook = "", ns.String(), true, false
			log.Info("endgate mode: Java players' logins are signed with the forwarding key for Endstone's [proxies.endgate] (no xuidforward hook)",
				"key_file", endgateFile, "kid", bridge.EndgateKeyID(&key.PublicKey))
			if !endgateOn {
				log.Warn("endgate_key_file is set but endstone.toml does not have [proxies.endgate] enabled = true; signing logins for endgate anyway")
			}
		}
	case endgateOn:
		log.Error("Endstone's [proxies.endgate] is enabled in endstone.toml, so this server refuses every login not signed with the " +
			"forwarding key, Java players' included. Set endgate_key_file under [bedrock] in plugins/delta/config.toml to the " +
			"forwarding PRIVATE key (the PEM whose public half is the server's keys/forwarding_key.pem; for Beacon, its " +
			"endstone-forwarding.key), or turn [proxies.endgate] off.")
	}
	if o.Identity != nil {
		identity, secret, useHook, endgate = o.Identity, "", false, true
	}
	jcfg := jserver.Config{
		AcceptTransfers:      strings.EqualFold(opt("accept_transfers"), "true"),
		CompressionThreshold: 256,
		Brand:                bridge.ProductName,
		VelocitySecret:       veloSecret,
		SessionServer:        opt("session_server"),
		Log:                  log.With("part", "java login"),
		Status: func() jserver.Status {
			return jserver.Status{MOTD: motd, MaxPlayers: maxPlayers, Online: bridge.Online()}
		},
	}
	var names *premiumNames
	if acct.JavaAuth == javaAuthPremium && len(veloSecret) == 0 {
		names = newPremiumNames(log.With("part", "java login"), premiumCacheFile(cfg.DataDir), nil)
	}
	applyJavaAuth(&jcfg, acct, names)
	// The Java port answers HTTP too: Java clients download the converted resource pack there.
	ln, err := o.Listener, error(nil)
	if ln == nil {
		ln, err = net.Listen("tcp", cfg.Listen)
	}
	if err != nil {
		return nil, fmt.Errorf("java listener on %s: %w", cfg.Listen, err)
	}
	l, err := jserver.ListenOn(newPortMux(ln, bridge.PackHandler()), jcfg)
	if err != nil {
		_ = ln.Close()
		return nil, fmt.Errorf("java listener on %s: %w", cfg.Listen, err)
	}
	s := &bridgeService{logs: logs, l: l, done: make(chan struct{}), secret: secret, namespace: namespaceStr, endgate: endgate}
	bc := bridge.Config{
		Log:          log,
		Target:       cfg.Bedrock,
		DataDir:      cfg.DataDir,
		ViewDistance: view,
		LangFile:     opt("lang_file"),
		Options:      cfg.Options,
		Identity:     identity,
		Route:        o.Route,
	}
	host.Go("bridge", func() {
		defer close(s.done)
		bridge.Run(bc, l)
	}, nil)
	log.Info("Java listener started", "addr", l.Addr().String(), "bedrock", cfg.Bedrock, "account_mode", accountMode,
		"mojang_check", acct.JavaAuth, "velocity", len(veloSecret) > 0, "stable_xuid", useHook || endgate, "endgate", endgate)
	return s, nil
}

func (s *bridgeService) Stop(deadline time.Time) error {
	ctx, cancel := context.WithDeadline(context.Background(), deadline)
	defer cancel()
	err := bridge.Stop(ctx, "The server is restarting.")
	select {
	case <-s.done:
	case <-ctx.Done():
		if err == nil {
			err = ctx.Err()
		}
	}
	if err != nil {
		return fmt.Errorf("bridge did not stop in time: %w", err)
	}
	return nil
}

func (s *bridgeService) Call(method string, params json.RawMessage) (any, error) {
	switch method {
	case "players":
		return bridge.Players(), nil
	case "status":
		return map[string]any{"online": bridge.Online(), "listen": s.l.Addr().String()}, nil
	case "identity_secret":
		// The per-start trust secret, for the loopback plugin hook. Empty in offline mode (no
		// hook needed). Returned only through this in-process call; never logged.
		return map[string]any{"secret": s.secret, "namespace": s.namespace, "endgate": s.endgate}, nil
	}
	return nil, errors.New("unknown method " + method)
}

// logHandler is a slog.Handler writing to the host's log queue: "message key=value ...".
type logHandler struct {
	logs  *host.Logs
	attrs []slog.Attr
	group string
}

func (h *logHandler) Enabled(_ context.Context, l slog.Level) bool {
	return l >= slog.LevelInfo || h.logs.DebugOn() // debug follows jb_call("debug", ...)
}

func (h *logHandler) Handle(_ context.Context, r slog.Record) error {
	var b strings.Builder
	b.WriteString(r.Message)
	write := func(a slog.Attr) {
		if a.Equal(slog.Attr{}) {
			return
		}
		b.WriteByte(' ')
		if h.group != "" {
			b.WriteString(h.group + ".")
		}
		b.WriteString(a.Key)
		b.WriteByte('=')
		v := a.Value.Resolve().String()
		if strings.ContainsAny(v, " \t\"") && !strings.Contains(v, "\n") {
			v = strconv.Quote(v)
		}
		b.WriteString(v)
	}
	for _, a := range h.attrs {
		write(a)
	}
	r.Attrs(func(a slog.Attr) bool { write(a); return true })
	lvl := host.Info
	switch {
	case r.Level >= slog.LevelError:
		lvl = host.Error
	case r.Level >= slog.LevelWarn:
		lvl = host.Warn
	case r.Level < slog.LevelInfo:
		lvl = host.Debug
	}
	h.logs.Add(lvl, "%s", b.String())
	return nil
}

func (h *logHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	n := *h
	n.attrs = append(append([]slog.Attr(nil), h.attrs...), attrs...)
	return &n
}

func (h *logHandler) WithGroup(name string) slog.Handler {
	n := *h
	if n.group != "" {
		name = n.group + "." + name
	}
	n.group = name
	return &n
}
