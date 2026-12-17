package bridge

import (
	"context"
	"encoding/base64"
	"strings"
	"testing"
	"time"

	"github.com/sandertv/gophertunnel/minecraft"
	"github.com/sandertv/gophertunnel/minecraft/protocol/login"
)

// A login dialed over TCP with a Beacon signer carries Beacon's claim in its client data.
func TestSignedTCPLogin(t *testing.T) {
	l, err := minecraft.ListenConfig{AuthenticationDisabled: true}.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	got := make(chan string, 1)
	go func() {
		c, err := l.Accept()
		if err != nil {
			got <- "accept: " + err.Error()
			return
		}
		got <- string(c.(*minecraft.Conn).ConnectionRequest())
		_ = c.Close()
	}()
	signed := false
	e := &endgateLogin{backend: "lobby", sign: func(ctx context.Context, r SignRequest) (SignResult, error) {
		signed = r.Backend == "lobby" && r.IdentityPublicKey != ""
		return SignResult{Forwarding: "beacon", Field: "BeaconTestClaim", Claim: []byte(`{"v":1,"x":"marker-123"}`)}, nil
	}}
	ctx, cancel := context.WithTimeout(withEndgate(context.Background(), e), 5*time.Second)
	defer cancel()
	d := minecraft.Dialer{IdentityData: login.IdentityData{DisplayName: "T", XUID: "2535400000000001", Identity: "8c6a2b0e-0000-3000-8000-000000000001"},
		KeepXBLIdentityData: true, DisablePortFollowing: true}
	go func() { _, _ = d.DialContext(ctx, tcpSignedNetwork, l.Addr().String()) }()
	var req string
	select {
	case req = <-got:
	case <-ctx.Done():
		t.Fatal("no login arrived")
	}
	if !signed {
		t.Fatal("Beacon was not asked to sign")
	}
	found := false
	for _, part := range strings.Split(req, ".") {
		b, err := base64.RawURLEncoding.DecodeString(part)
		if err == nil && strings.Contains(string(b), "marker-123") && strings.Contains(string(b), "BeaconTestClaim") {
			found = true
		}
	}
	if !found {
		t.Fatal("the claim is not in the login's client data")
	}
}
