package builtin

import (
	"net"
	"testing"

	"delta/core/host"
)

func testRouter(t *testing.T, raw map[string]any) *Router {
	t.Helper()
	s, err := ParseSettings(raw)
	if err != nil {
		t.Fatal(err)
	}
	r := &Router{s: s, log: func(host.Level, string, ...any) {}}
	r.SetBackends([]Backend{{Name: "lobby"}, {Name: "survival"}, {Name: "crossfly", JavaNative: true, JavaAddress: "x:1"}, {Name: "raknetty"}})
	return r
}

func TestRouteHostServesEveryTransport(t *testing.T) {
	r := testRouter(t, map[string]any{"hosts": map[string]any{"play.example.com": "survival"}, "default": "lobby"})
	if got := r.Served(); len(got) != 3 {
		t.Fatalf("served %v: every server but the java-native one (Beacon dials them all)", got)
	}
	for h, want := range map[string]string{"play.example.com": "survival", "raknetty.example.com": "raknetty", "crossfly.x": "lobby", "": "lobby"} {
		target, name, err := r.route(h, nil)
		if err != nil || name != want || target != "beacon:"+want {
			t.Errorf("%q: %s %s %v, want %s", h, target, name, err, want)
		}
	}
}

func TestRouteByLocalAddress(t *testing.T) {
	r := testRouter(t, map[string]any{"route": "local", "locals": map[string]any{"127.0.0.2": "survival", "127.0.0.3": "lobby"},
		"hosts": map[string]any{"s.example.com": "survival"}, "default": "lobby"})
	if n, _ := r.Route("x", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 2), Port: 25570}); n != "survival" {
		t.Errorf("127.0.0.2: %s", n)
	}
	if n, _ := r.Route("s.example.com", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 9)}); n != "survival" {
		t.Errorf("unknown local address falls back to the hostname: %s", n)
	}
	if n, _ := r.Route("nothing", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 9)}); n != "lobby" {
		t.Errorf("default: %s", n)
	}
	if _, err := ParseSettings(map[string]any{"route": "local"}); err == nil {
		t.Error("route = local without locals accepted")
	}
}

func TestVelocityMeansJavaProxied(t *testing.T) {
	s, _ := ParseSettings(map[string]any{"velocity_secret_file": "forwarding.secret", "listen": "127.0.0.1:25570", "mode": "builtin"})
	if !s.JavaProxied() || !s.loopbackOnly() {
		t.Fatal("velocity_secret_file should make Delta Java-proxied, on loopback")
	}
	if _, ok := s.Options["mode"]; ok {
		t.Fatal("Beacon's mode key reached Delta's options")
	}
	s, _ = ParseSettings(nil)
	if s.JavaProxied() {
		t.Fatal("no velocity: not proxied")
	}
}
