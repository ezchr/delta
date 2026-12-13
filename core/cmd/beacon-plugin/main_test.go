package main

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"testing"

	"delta/core/host"
)

func testRouter(t *testing.T, raw map[string]any) *router {
	t.Helper()
	s, err := parseSettings(raw)
	if err != nil {
		t.Fatal(err)
	}
	r := &router{s: s, log: func(host.Level, string, ...any) {}}
	r.setBackends([]backend{
		{Name: "lobby", Address: "http://127.0.0.1:19133", Transport: "nethernet", Forwarding: "endstone"},
		{Name: "survival", Address: "http://127.0.0.1:19134", Transport: "nethernet", Forwarding: "beacon"},
		{Name: "crossfly", Address: "127.0.0.1:19135", Transport: "raknet", JavaNative: true},
		{Name: "old", Address: "127.0.0.1:19136", Transport: "raknet"},
	})
	return r
}

func TestRouteByHost(t *testing.T) {
	r := testRouter(t, map[string]any{"hosts": map[string]any{"play.example.com": "survival"}, "default": "lobby"})
	if got := r.served(); len(got) != 3 || got[0] != "lobby" || got[1] != "survival" || got[2] != "old" {
		t.Fatalf("served %v (crossfly is java-native; old is RakNet, served without login signing)", got)
	}
	cases := map[string]string{
		"play.example.com":             "survival",
		"PLAY.example.com.":            "survival",
		"play.example.com\x00FML3\x00": "survival",
		"survival.example.com":         "survival",
		"lobby.example.com:25565":      "lobby",
		"example.com":                  "lobby", // default
		"crossfly.example.com":         "lobby", // java-native: not served, default instead
	}
	for h, want := range cases {
		target, name, err := r.route(h, nil)
		if err != nil || name != want {
			t.Errorf("%q: %s %v, want %s", h, name, err, want)
		}
		if name == "survival" && target != "nethernet:http://127.0.0.1:19134" {
			t.Errorf("target %s", target)
		}
	}
}

func TestRouteByPortAndServerList(t *testing.T) {
	r := testRouter(t, map[string]any{"route": "port", "ports": map[string]any{"lobby": float64(25570), "survival": float64(25571)},
		"servers": []any{"survival"}})
	if _, name, err := r.route("x", &net.TCPAddr{Port: 25571}); err != nil || name != "survival" {
		t.Errorf("port 25571: %s %v", name, err)
	}
	// lobby is not in servers: its port refuses.
	if _, _, err := r.route("x", &net.TCPAddr{Port: 25570}); err == nil {
		t.Error("lobby served though not in servers")
	}
	if _, err := parseSettings(map[string]any{"route": "port"}); err == nil {
		t.Error("route = port without ports accepted")
	}
	if _, err := parseSettings(map[string]any{"route": "moon"}); err == nil {
		t.Error("unknown route accepted")
	}
	s, _ := parseSettings(map[string]any{"account_mode": "offline", "options": map[string]any{"view_distance": float64(8)}})
	if s.Options["account_mode"] != "offline" || s.Options["view_distance"] != "8" {
		t.Errorf("options %v", s.Options)
	}
}

func TestBackendsChangedReroutes(t *testing.T) {
	r := testRouter(t, nil)
	r.setBackends([]backend{{Name: "new", Address: "http://127.0.0.1:1", Transport: "nethernet"}})
	if _, name, err := r.route("anything", nil); err != nil || name != "new" {
		t.Errorf("%s %v", name, err)
	}
}

// fakeBeacon answers the plugin API on one connection.
func fakeBeacon(t *testing.T, perms []string) string {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		sc := bufio.NewScanner(c)
		for sc.Scan() {
			var m map[string]any
			json.Unmarshal(sc.Bytes(), &m)
			var res any
			var rerr any
			switch m["method"] {
			case "hello":
				p := m["params"].(map[string]any)
				if p["secret"] != "s" {
					rerr = map[string]any{"code": -32004, "message": "wrong secret"}
				} else {
					res = map[string]any{"api_version": 1, "beacon_version": "t", "permissions": perms, "config": map[string]any{"listen": "x"}}
				}
			case "login.sign":
				p := m["params"].(map[string]any)
				res = map[string]any{"forwarding": "endstone", "token": "tok-" + p["backend"].(string)}
			}
			if m["id"] == nil {
				continue
			}
			b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": m["id"], "result": res, "error": rerr})
			c.Write(append(b, '\n'))
		}
	}()
	return ln.Addr().String()
}

func TestClientHelloAndSign(t *testing.T) {
	c, err := dialBeacon(fakeBeacon(t, []string{"sign-logins"}))
	if err != nil {
		t.Fatal(err)
	}
	h, err := c.hello("s", "test")
	if err != nil || h.Config["listen"] != "x" {
		t.Fatalf("%+v %v", h, err)
	}
	var res struct{ Token string }
	if err := c.call(context.Background(), "login.sign", map[string]any{"backend": "lobby"}, &res); err != nil || res.Token != "tok-lobby" {
		t.Fatalf("%+v %v", res, err)
	}
}

func TestClientWrongSecretAndNoPermission(t *testing.T) {
	c, _ := dialBeacon(fakeBeacon(t, []string{"sign-logins"}))
	if _, err := c.hello("bad", "test"); err == nil {
		t.Error("wrong secret accepted")
	}
	c2, _ := dialBeacon(fakeBeacon(t, nil))
	if _, err := c2.hello("s", "test"); err == nil {
		t.Error("ran without the sign-logins permission")
	}
}
