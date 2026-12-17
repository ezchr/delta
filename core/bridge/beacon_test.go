package bridge

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/json"
	"testing"

	"github.com/go-jose/go-jose/v4"
	"github.com/google/uuid"
	"github.com/sandertv/gophertunnel/minecraft/protocol/login"
)

func offlineRequest(t *testing.T, key *ecdsa.PrivateKey) []byte {
	t.Helper()
	return login.EncodeOffline(login.IdentityData{DisplayName: "Steve", XUID: "2535411111111111", Identity: uuid.New().String()},
		login.ClientData{GameVersion: "1.26.60"}, key, false)
}

func TestSignedRequestEndstone(t *testing.T) {
	key, _ := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	var got SignRequest
	e := &endgateLogin{backend: "lobby", Address: "203.0.113.5", sign: func(_ context.Context, r SignRequest) (SignResult, error) {
		got = r
		return SignResult{Forwarding: "endstone", Token: "BEACON.SIGNED.TOKEN"}, nil
	}}
	offline := offlineRequest(t, key)
	out, err := signedRequest(e, offline, key)
	if err != nil {
		t.Fatal(err)
	}
	if got.Backend != "lobby" || got.XUID != "2535411111111111" || got.Name != "Steve" || got.Address != "203.0.113.5" {
		t.Errorf("request %+v", got)
	}
	pub := login.MarshalPublicKey(&key.PublicKey)
	var cpk string
	_ = json.Unmarshal(got.Claims["cpk"], &cpk)
	if cpk != pub || got.IdentityPublicKey != pub {
		t.Error("the claims Beacon signs must name Delta's own connection key as cpk")
	}
	auth, cd, _ := splitLoginRequest(out)
	var a struct {
		AuthenticationType int
		Token              string
	}
	_ = json.Unmarshal(auth, &a)
	if a.Token != "BEACON.SIGNED.TOKEN" || a.AuthenticationType != 0 {
		t.Errorf("auth %s", auth)
	}
	_, cd0, _ := splitLoginRequest(offline)
	if string(cd) != string(cd0) {
		t.Error("client data changed")
	}
}

func TestSignedRequestBeaconClaim(t *testing.T) {
	key, _ := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	e := &endgateLogin{backend: "df", sign: func(_ context.Context, r SignRequest) (SignResult, error) {
		return SignResult{Forwarding: "beacon", Field: "BeaconForwarding", Claim: json.RawMessage(`{"v":1,"xuid":"` + r.XUID + `"}`)}, nil
	}}
	out, err := signedRequest(e, offlineRequest(t, key), key)
	if err != nil {
		t.Fatal(err)
	}
	_, cd, _ := splitLoginRequest(out)
	sig, err := jose.ParseSigned(string(cd), []jose.SignatureAlgorithm{jose.ES384})
	if err != nil {
		t.Fatal(err)
	}
	payload, err := sig.Verify(&key.PublicKey)
	if err != nil {
		t.Fatalf("client data not signed with the connection key: %v", err)
	}
	var m map[string]json.RawMessage
	_ = json.Unmarshal(payload, &m)
	if string(m["BeaconForwarding"]) != `{"v":1,"xuid":"2535411111111111"}` {
		t.Errorf("claim %s", m["BeaconForwarding"])
	}
	if _, ok := m["GameVersion"]; !ok {
		t.Error("client data lost its fields")
	}
}

func TestSignedRequestRefusals(t *testing.T) {
	key, _ := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	for name, res := range map[string]SignResult{
		"unknown mode": {Forwarding: "moon"},
		"no token":     {Forwarding: "endstone"},
		"no claim":     {Forwarding: "beacon"},
	} {
		e := &endgateLogin{sign: func(context.Context, SignRequest) (SignResult, error) { return res, nil }}
		if _, err := signedRequest(e, offlineRequest(t, key), key); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestSignedIdentityKeepsDerivedXUID(t *testing.T) {
	j := JavaPlayer{Name: "Steve", UUID: uuid.MustParse("069a79f4-44e9-4726-a5be-fca90e38aaf5"), Backend: "lobby", Address: "1.2.3.4"}
	s := SignedIdentity{Sign: func(context.Context, SignRequest) (SignResult, error) { return SignResult{}, nil }}
	bl, err := s.BedrockLogin(context.Background(), j)
	if err != nil {
		t.Fatal(err)
	}
	o, _ := OnlineIdentity{}.BedrockLogin(context.Background(), j)
	if bl.IdentityData.XUID != o.IdentityData.XUID || bl.IdentityData.Identity != o.IdentityData.Identity {
		t.Error("a Java player must be the same Bedrock player inside Beacon as with the Endstone plugin")
	}
	if bl.endgate == nil || bl.endgate.backend != "lobby" || bl.trustSecret != "" {
		t.Errorf("%+v", bl)
	}
}
