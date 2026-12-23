package main

import (
	"bytes"
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"delta/core/bridge"

	"github.com/sandertv/gophertunnel/minecraft/protocol/login"
	"golang.org/x/oauth2"
)

func TestBedrockAddress(t *testing.T) {
	for in, want := range map[string]string{
		"play.example.com": "play.example.com:19132", " 10.0.0.1:19140\r\n": "10.0.0.1:19140",
		"::1": "[::1]:19132", "[::1]:5": "[::1]:5", "": "", "a:b": "", "a:70000": "", ":19132": "", "http://a": "",
	} {
		if got, err := bedrockAddress(in); got != want || (err == nil) != (want != "") {
			t.Errorf("%q: %q, %v; want %q", in, got, err, want)
		}
	}
}

func TestPortTaken(t *testing.T) {
	for _, addr := range []string{"127.0.0.1:0", ":0"} {
		l, err := net.Listen("tcp", addr)
		if err != nil {
			t.Fatal(err)
		}
		_, err = listenLocal(l.Addr().(*net.TCPAddr).Port)
		if err == nil || !strings.Contains(err.Error(), "already in use") {
			t.Errorf("%s: %v", addr, err)
		}
		l.Close()
	}
}

type fakeSource struct {
	t   *oauth2.Token
	err error
}

func (f *fakeSource) Token() (*oauth2.Token, error) { return f.t, f.err }

// The login is the token source alone: no name, id or XUID made up by the bridge.
func TestIdentity(t *testing.T) {
	src := &fakeSource{t: &oauth2.Token{AccessToken: "a"}}
	l, err := xboxIdentity{src}.BedrockLogin(context.Background(), bridge.JavaPlayer{Name: "Someone"})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(l, &bridge.BedrockLogin{TokenSource: src}) || !reflect.DeepEqual(l.IdentityData, login.IdentityData{}) {
		t.Fatalf("more than the token source in the login")
	}
}

func TestTokenFile(t *testing.T) {
	file := filepath.Join(t.TempDir(), "token.json")
	var out bytes.Buffer
	if readToken(file, &out) != nil || out.Len() > 0 {
		t.Fatal("no file: no token and nothing said")
	}
	old := &oauth2.Token{AccessToken: "secret1", RefreshToken: "secret2", TokenType: "bearer", Expiry: time.Now().Add(time.Hour)}
	if err := writeToken(file, old); err != nil {
		t.Fatal(err)
	}
	// A token still valid is used as is, without the network.
	src, err := xboxLogin(context.Background(), file, &out)
	if err != nil {
		t.Fatal(err)
	}
	if tok, err := src.Token(); err != nil || tok.AccessToken != "secret1" || out.Len() > 0 {
		t.Fatalf("%v, said %q", err, out.String())
	}
	// A refreshed one is saved.
	s := &savingSource{src: &fakeSource{t: &oauth2.Token{AccessToken: "n1", RefreshToken: "n2"}}, file: file, last: "secret1"}
	if _, err := s.Token(); err != nil {
		t.Fatal(err)
	}
	if got := readToken(file, &out); got == nil || got.RefreshToken != "n2" {
		t.Fatal("refreshed token not saved")
	}
	// A broken file is reported without its contents.
	_ = os.WriteFile(file, []byte("secret3"), 0o600)
	if readToken(file, &out) != nil || out.Len() == 0 || strings.Contains(out.String(), "secret") {
		t.Fatalf("broken file: %q", out.String())
	}
}

func TestLoginExpired(t *testing.T) {
	if !loginExpired(&oauth2.RetrieveError{ErrorCode: "invalid_grant"}) || loginExpired(errors.New("no network")) {
		t.Fatal("wrong")
	}
}

func TestTransferRoute(t *testing.T) {
	r := router{home: "a:1"}
	r.transferred("b:2")
	if x, y := r.pick(), r.pick(); x != "b:2" || y != "a:1" {
		t.Fatal(x, y)
	}
}
