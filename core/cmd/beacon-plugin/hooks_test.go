package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"net"
	"strings"
	"sync"
	"testing"

	"delta/core/bridge"
	"delta/core/host"
)

// recBeacon answers the plugin's calls with canned results and records them.
type recBeacon struct {
	mu    sync.Mutex
	calls []string
}

func startFakeBeacon(t *testing.T, answer func(method string, params json.RawMessage) (any, *struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
})) (*client, *recBeacon) {
	t.Helper()
	a, b := net.Pipe()
	t.Cleanup(func() { a.Close(); b.Close() })
	f := &recBeacon{}
	go func() {
		sc := bufio.NewScanner(b)
		for sc.Scan() {
			var m wireMsg
			if json.Unmarshal(sc.Bytes(), &m) != nil || m.ID == nil {
				continue
			}
			f.mu.Lock()
			f.calls = append(f.calls, m.Method+" "+string(m.Params))
			f.mu.Unlock()
			res, e := answer(m.Method, m.Params)
			out := map[string]any{"jsonrpc": "2.0", "id": *m.ID}
			if e != nil {
				out["error"] = e
			} else {
				out["result"] = res
			}
			bs, _ := json.Marshal(out)
			b.Write(append(bs, '\n'))
		}
	}()
	return newClient(a), f
}

type rpcErr = struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func TestBeaconRefusalReachesThePlayer(t *testing.T) {
	err := beaconErr(&apiError{Code: codeRefused, Message: "You are banned from this network."})
	var r *bridge.Refused
	if !errors.As(err, &r) || r.Message != "You are banned from this network." {
		t.Fatalf("got %v", err)
	}
	if other := beaconErr(&apiError{Code: -32003, Message: "x"}); errors.As(other, &r) {
		t.Fatal("a plain failure became a refusal")
	}
}

func TestHooksFollowPermissions(t *testing.T) {
	c, _ := startFakeBeacon(t, func(string, json.RawMessage) (any, *rpcErr) { return map[string]any{}, nil })
	h := (&beaconLink{c: c, log: func(host.Level, string, ...any) {}}).hooks()
	if h.Joined != nil || h.Chat != nil || h.Command != nil {
		t.Fatal("hooks without permissions")
	}
	h = (&beaconLink{c: c, players: true, log: func(host.Level, string, ...any) {}}).hooks()
	if h.Joined == nil || h.Chat == nil || h.Command != nil {
		t.Fatal("players only: commands must stay off")
	}
	h = (&beaconLink{c: c, players: true, commands: true, log: func(host.Level, string, ...any) {}}).hooks()
	if h.Command == nil || h.Complete == nil {
		t.Fatal("commands missing")
	}
}

func TestBehindVelocityTheProxyChecksMutesAndOwnsItsCommands(t *testing.T) {
	var joined map[string]any
	c, _ := startFakeBeacon(t, func(m string, p json.RawMessage) (any, *rpcErr) {
		if m == "players.join" {
			json.Unmarshal(p, &joined)
		}
		if m == "commands.list" {
			return map[string]any{"commands": []map[string]any{{"name": "server"}, {"name": "glist"}, {"name": "send"}, {"name": "ban"}}}, nil
		}
		return map[string]any{}, nil
	})
	b := &beaconLink{c: c, players: true, commands: true, proxied: true, log: func(host.Level, string, ...any) {}}
	h := b.hooks()
	if h.Chat != nil {
		t.Fatal("behind Velocity, chat.check (mutes) is the proxy's")
	}
	if h.Joined == nil || h.Command == nil {
		t.Fatal("players and Beacon-only commands stay")
	}
	_ = joined
}

func TestChatAndCommandsGoToBeacon(t *testing.T) {
	c, f := startFakeBeacon(t, func(method string, params json.RawMessage) (any, *rpcErr) {
		switch method {
		case "chat.check":
			return map[string]any{"allow": false, "lines": []string{"§cYou are muted (59m)."}}, nil
		case "commands.run":
			if strings.Contains(string(params), "glist") {
				return map[string]any{"handled": true, "lines": []string{"1 players online."}}, nil
			}
			return map[string]any{"handled": false}, nil
		case "commands.complete":
			return map[string]any{"suggestions": []string{"lobby", "pvp"}}, nil
		}
		return nil, &rpcErr{Code: -32601, Message: "no method"}
	})
	h := (&beaconLink{c: c, players: true, commands: true, log: func(host.Level, string, ...any) {}}).hooks()
	p := &bridge.Player{}
	if allow, lines := h.Chat(p, "hi"); allow || len(lines) != 1 {
		t.Fatalf("muted chat: %v %v", allow, lines)
	}
	if handled, lines, err := h.Command(p, "glist"); !handled || err != nil || lines[0] != "1 players online." {
		t.Fatalf("glist: %v %v %v", handled, lines, err)
	}
	if handled, _, _ := h.Command(p, "msg Steve hi"); handled {
		t.Fatal("a command Beacon handed back was kept")
	}
	if got := h.Complete(p, "server "); len(got) != 2 {
		t.Fatalf("complete: %v", got)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.calls) != 4 || !strings.HasPrefix(f.calls[1], `commands.run {"line":"glist"`) {
		t.Fatalf("calls: %q", f.calls)
	}
}

func TestChatGoesOnWhenBeaconIsAway(t *testing.T) {
	c, _ := startFakeBeacon(t, func(string, json.RawMessage) (any, *rpcErr) {
		return nil, &rpcErr{Code: -32002, Message: "not provided"}
	})
	h := (&beaconLink{c: c, players: true, log: func(host.Level, string, ...any) {}}).hooks()
	if allow, _ := h.Chat(&bridge.Player{}, "hi"); !allow {
		t.Fatal("chat dropped when Beacon could not check it")
	}
}

func TestLookupAndTargets(t *testing.T) {
	r := testRouter(t, map[string]any{})
	r.setBackends(append(r.all, backend{Name: "signedrak", Address: "127.0.0.1:19137", Transport: "raknet", Forwarding: "endstone"}))
	if _, served, ok := r.lookup("crossfly"); served || !ok {
		t.Fatalf("crossfly: served %v known %v", served, ok)
	}
	if b, served, ok := r.lookup("LOBBY"); !served || !ok || b.Name != "lobby" {
		t.Fatalf("lobby: %v %v %v", b, served, ok)
	}
	if _, _, ok := r.lookup("nowhere"); ok {
		t.Fatal("found a server Beacon does not have")
	}
	if _, served, _ := r.lookup("signedrak"); served {
		t.Fatal("a RakNet server with endstone forwarding is served unsigned")
	}
	if tg, err := (backend{Transport: "tcp", Address: "127.0.0.1:1"}).target(); err != nil || tg != "tcp:127.0.0.1:1" {
		t.Fatalf("tcp: %q %v", tg, err)
	}
}

func TestNotificationsForUnknownPlayers(t *testing.T) {
	l := &beaconLink{log: func(host.Level, string, ...any) {}}
	for _, m := range []string{"player.kick", "player.message", "player.move"} {
		if !l.notified(m, json.RawMessage(`{"xuid":"1"}`)) {
			t.Fatalf("%s not taken", m)
		}
	}
	if l.notified("backends.changed", json.RawMessage(`{}`)) {
		t.Fatal("took a notification that is not API 2's")
	}
}
