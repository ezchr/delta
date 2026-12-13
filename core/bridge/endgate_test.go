package bridge

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/google/uuid"
	"github.com/sandertv/gophertunnel/minecraft/protocol"
	"github.com/sandertv/gophertunnel/minecraft/protocol/login"
	"github.com/sandertv/gophertunnel/minecraft/protocol/packet"
)

func TestEndgateLoginIsSignedWithTheForwardingKey(t *testing.T) {
	fwd, _ := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	dialKey, _ := ecdsa.GenerateKey(elliptic.P384(), rand.Reader) // gophertunnel's own per-dial key
	id := login.IdentityData{XUID: "2535412345678901", DisplayName: "Steve", Identity: "6e327061-636b-3300-8000-000000000001"}
	offline := login.EncodeOffline(id, login.ClientData{ThirdPartyName: "Steve"}, dialKey, false)
	now := time.Unix(1_800_000_000, 0)
	req, err := endgateRequest(&endgateLogin{Key: fwd, Address: "203.0.113.5"}, offline, now)
	if err != nil {
		t.Fatal(err)
	}

	auth, clientData, err := splitLoginRequest(req)
	if err != nil {
		t.Fatal(err)
	}
	var r struct {
		AuthenticationType *uint8
		Token              string
		Certificate        any
	}
	if err := json.Unmarshal(auth, &r); err != nil {
		t.Fatal(err)
	}
	if r.AuthenticationType == nil || *r.AuthenticationType != 0 || r.Certificate != nil {
		t.Fatalf("want a full login with only a token: %s", auth)
	}
	tok, err := jose.ParseSigned(r.Token, []jose.SignatureAlgorithm{jose.ES384})
	if err != nil {
		t.Fatal(err)
	}
	kid := EndgateKeyID(&fwd.PublicKey)
	if tok.Signatures[0].Header.KeyID != kid {
		t.Fatalf("kid %q, want the forwarding key's base64 public key", tok.Signatures[0].Header.KeyID)
	}
	if _, err := tok.Verify(&dialKey.PublicKey); err == nil {
		t.Fatal("the token must not verify with the dial key (not self-signed)")
	}
	payload, err := tok.Verify(&fwd.PublicKey)
	if err != nil {
		t.Fatalf("the token must verify with the forwarding key: %v", err)
	}
	var c struct {
		XID, XName, CPK, IPT string
		Exp, Iat             int64
		Info                 struct {
			Version int
			Address string
		} `json:"endgate:player_info"`
	}
	if err := json.Unmarshal(payload, &c); err != nil {
		t.Fatal(err)
	}
	if c.XID != id.XUID || c.XName != "Steve" || c.IPT != "PlayFab" {
		t.Fatalf("identity claims: %s", payload)
	}
	if c.CPK != kid || c.Iat != now.Unix() || c.Exp != now.Add(time.Hour).Unix() {
		t.Fatalf("cpk, iat and exp: %s", payload)
	}
	if c.Info.Version != 1 || c.Info.Address != "203.0.113.5" {
		t.Fatalf("player info: %s", payload)
	}
	cd, err := jose.ParseSigned(string(clientData), []jose.SignatureAlgorithm{jose.ES384})
	if err != nil {
		t.Fatal(err)
	}
	cdPayload, err := cd.Verify(&fwd.PublicKey)
	if err != nil {
		t.Fatalf("the client data must be signed by the cpk's key: %v", err)
	}
	var cdc login.ClientData
	if err := json.Unmarshal(cdPayload, &cdc); err != nil || cdc.ThirdPartyName != "Steve" {
		t.Fatalf("client data must carry over: %s %v", cdPayload, err)
	}
	// What BDS reads: the token's identity, with the forwarding key as the client key.
	if got := login.MarshalPublicKey(&fwd.PublicKey); got != c.CPK {
		t.Fatal("cpk mismatch")
	}
}

func TestEndgateRewritesTheLoginBatch(t *testing.T) {
	fwd, _ := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	dialKey, _ := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	id := login.IdentityData{XUID: "2535400000000002", DisplayName: "Alex"}
	pk := &packet.Login{ClientProtocol: 900, ConnectionRequest: login.EncodeOffline(id, login.ClientData{}, dialKey, false)}
	batch := encodeBatch(t, packet.FlateCompression, pk)

	e := &endgateLogin{Key: fwd, Address: "198.51.100.7"}
	out, found, err := rewriteLoginBatch(batch, nil, func(req []byte) ([]byte, error) { return endgateRequest(e, req, time.Now()) })
	if err != nil || !found {
		t.Fatalf("found %v err %v", found, err)
	}
	if out[0] != batch[0] {
		t.Fatal("the compression must stay")
	}
	raw, err := packet.FlateCompression.Decompress(out[1:], 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	r := bytes.NewReader(raw)
	var n uint32
	_ = protocol.Varuint32(r, &n)
	var h packet.Header
	_ = h.Read(r)
	var got packet.Login
	if h.PacketID != packet.IDLogin || decodeLogin(&got, r) != nil || got.ClientProtocol != 900 {
		t.Fatalf("login packet: %+v %+v", h, got)
	}
	auth, _, _ := splitLoginRequest(got.ConnectionRequest)
	var a struct{ Token string }
	_ = json.Unmarshal(auth, &a)
	tok, err := jose.ParseSigned(a.Token, []jose.SignatureAlgorithm{jose.ES384})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tok.Verify(&fwd.PublicKey); err != nil {
		t.Fatalf("rewritten login must be signed with the forwarding key: %v", err)
	}

	// The batch before compression (RequestNetworkSettings) passes through.
	if _, found, _ := rewriteLoginBatch([]byte{0x06, 0xc1, 0, 0, 0, 0x03}, nil, nil); found {
		t.Fatal("a batch without a login must not be touched")
	}
}

func encodeBatch(t *testing.T, comp packet.Compression, pk packet.Packet) []byte {
	t.Helper()
	buf := bytes.NewBuffer(nil)
	h := packet.Header{PacketID: pk.ID()}
	_ = h.Write(buf)
	pk.Marshal(protocol.NewWriter(buf, 0))
	enc := bytes.NewBuffer(nil)
	enc.Write([]byte{0x00})
	enc.Truncate(0)
	var l [5]byte
	n := 0
	for x := uint32(buf.Len()); ; x >>= 7 {
		if x < 0x80 {
			l[n] = byte(x)
			n++
			break
		}
		l[n] = byte(x) | 0x80
		n++
	}
	enc.Write(l[:n])
	enc.Write(buf.Bytes())
	c, err := comp.Compress(enc.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	return append([]byte{byte(comp.EncodeCompression())}, c...)
}

func TestLoadEndgateKey(t *testing.T) {
	key, _ := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	der, _ := x509.MarshalECPrivateKey(key)
	dir := t.TempDir()
	f := filepath.Join(dir, "endstone-forwarding.key")
	_ = os.WriteFile(f, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: der}), 0o600)
	got, err := LoadEndgateKey(f)
	if err != nil || !got.Equal(key) {
		t.Fatalf("%v", err)
	}
	pub, _ := x509.MarshalPKIXPublicKey(&key.PublicKey)
	pf := filepath.Join(dir, "endstone-forwarding.pem")
	_ = os.WriteFile(pf, pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pub}), 0o644)
	if _, err := LoadEndgateKey(pf); err == nil {
		t.Fatal("the public key must be refused")
	}
	// The kid is the body of the public PEM Endstone reads.
	if EndgateKeyID(&key.PublicKey) != login.MarshalPublicKey(&key.PublicKey) {
		t.Fatal("kid")
	}
}

func TestEndgateIdentityKeepsTheDerivedXUID(t *testing.T) {
	key, _ := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	u := uuid.New()
	bl, err := EndgateIdentity{Key: key}.BedrockLogin(context.Background(), JavaPlayer{Name: "Steve", UUID: u, Address: "203.0.113.9:51234"})
	if err != nil {
		t.Fatal(err)
	}
	on, _ := OnlineIdentity{}.BedrockLogin(context.Background(), JavaPlayer{Name: "Steve", UUID: u})
	if bl.IdentityData != on.IdentityData {
		t.Fatalf("identity %+v, want the hook's %+v", bl.IdentityData, on.IdentityData)
	}
	if bl.endgate == nil || bl.endgate.Address != "203.0.113.9" || bl.trustSecret != "" || bl.selfSignedID != "" {
		t.Fatalf("login %+v", bl)
	}
	for in, want := range map[string]string{"1.2.3.4": "1.2.3.4", "[::1]:5": "::1", "": "127.0.0.1", "junk": "127.0.0.1"} {
		if got := addressIP(in); got != want {
			t.Errorf("addressIP(%q) = %q, want %q", in, got, want)
		}
	}
}
