package bridge

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/google/uuid"
	"github.com/sandertv/gophertunnel/minecraft/protocol/login"
)

// Inside Beacon (cmd/beacon-plugin): Beacon holds the forwarding keys of its servers and signs
// each Java player's login for the server it goes to, with that server's forwarding mode, so no
// private key ever reaches Delta. The login is made as for EndgateIdentity (the same derived XUID
// and UUID), but signed by Beacon:
//
//   - "endstone" (Endstone's [proxies.endgate]): the login token's claims, with Delta's own
//     per-connection key as cpk, go to Beacon, which adds iat, exp and endgate:player_info and
//     signs them with its forwarding key. The client data stays signed with Delta's key, which
//     also does the NetherNet identity and the encryption handshake.
//   - "beacon" (Beacon's claim, xuidforward): Beacon makes the BeaconForwarding claim, bound to
//     Delta's per-connection key; Delta puts it in the client data and signs that with its key.

// SignRequest is what Beacon gets to sign one login.
type SignRequest struct {
	Backend           string                     `json:"backend"`
	XUID              string                     `json:"-"`
	Name              string                     `json:"-"`
	Identity          string                     `json:"-"`
	Address           string                     `json:"-"`
	IdentityPublicKey string                     `json:"identity_public_key"`
	Claims            map[string]json.RawMessage `json:"claims,omitempty"`
}

// SignResult is Beacon's answer.
type SignResult struct {
	Forwarding string          `json:"forwarding"`
	Token      string          `json:"token,omitempty"`
	Field      string          `json:"field,omitempty"`
	Claim      json.RawMessage `json:"claim,omitempty"`
}

// SignFunc has a login signed (by Beacon).
type SignFunc func(ctx context.Context, r SignRequest) (SignResult, error)

// SignedIdentity is the provider for servers behind Beacon: derived identity, login signed by
// Sign for the player's backend (JavaPlayer.Backend).
type SignedIdentity struct {
	Sign      SignFunc
	Namespace uuid.UUID
	// Unsigned, when set, names backends whose logins go unsigned (RakNet/TCP servers with auth off).
	Unsigned func(backend string) bool
}

// BedrockLogin builds the login: the derived identity, signed through Sign at dial time.
func (s SignedIdentity) BedrockLogin(ctx context.Context, j JavaPlayer) (*BedrockLogin, error) {
	if s.Sign == nil {
		return nil, errors.New("no signer")
	}
	bl, err := OnlineIdentity{Namespace: s.Namespace}.BedrockLogin(ctx, j)
	if err != nil {
		return nil, err
	}
	bl.trustSecret, bl.selfSignedID = "", ""
	if s.Unsigned != nil && s.Unsigned(j.Backend) {
		return bl, nil
	}
	bl.endgate = &endgateLogin{sign: s.Sign, backend: j.Backend, Address: j.Address}
	return bl, nil
}

// signedRequest rewrites the offline login request gophertunnel made (signed with key, its
// per-connection key) into one signed by Beacon for e.backend.
func signedRequest(e *endgateLogin, offline []byte, key *ecdsa.PrivateKey) ([]byte, error) {
	if key == nil {
		return nil, errors.New("no connection key")
	}
	auth, clientData, err := splitLoginRequest(offline)
	if err != nil {
		return nil, err
	}
	var a struct {
		Token string `json:"Token"`
	}
	if err := json.Unmarshal(auth, &a); err != nil {
		return nil, fmt.Errorf("login request: %w", err)
	}
	claims := map[string]json.RawMessage{}
	if err := jwtPayload(a.Token, &claims); err != nil {
		return nil, fmt.Errorf("offline token: %w", err)
	}
	pub := login.MarshalPublicKey(&key.PublicKey)
	var xid, name, identity string
	_ = json.Unmarshal(claims["xid"], &xid)
	_ = json.Unmarshal(claims["xname"], &name)
	_ = json.Unmarshal(claims["leguuid"], &identity)
	if xid == "" {
		return nil, errors.New("the login has no XUID to sign")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	res, err := e.sign(ctx, SignRequest{Backend: e.backend, XUID: xid, Name: name, Identity: identity, Address: e.Address,
		IdentityPublicKey: pub, Claims: claims})
	if err != nil {
		return nil, fmt.Errorf("beacon did not sign the login: %w", err)
	}
	switch res.Forwarding {
	case "endstone":
		if res.Token == "" {
			return nil, errors.New("beacon sent no token")
		}
		if auth, err = json.Marshal(struct {
			AuthenticationType uint8  `json:"AuthenticationType"`
			Token              string `json:"Token"`
		}{0, res.Token}); err != nil { // 0: a full (online) login
			return nil, err
		}
	case "beacon":
		if res.Field == "" || len(res.Claim) == 0 {
			return nil, errors.New("beacon sent no claim")
		}
		var cd map[string]json.RawMessage
		if err := jwtPayload(string(clientData), &cd); err != nil {
			return nil, fmt.Errorf("client data: %w", err)
		}
		cd[res.Field] = res.Claim
		payload, err := json.Marshal(cd)
		if err != nil {
			return nil, err
		}
		signed, err := signES384(key, payload, map[jose.HeaderKey]any{"x5u": pub})
		if err != nil {
			return nil, err
		}
		clientData = []byte(signed)
	default:
		return nil, fmt.Errorf("beacon signed for forwarding %q, which this Delta does not know", res.Forwarding)
	}
	buf := bytes.NewBuffer(nil)
	_ = binary.Write(buf, binary.LittleEndian, int32(len(auth)))
	buf.Write(auth)
	_ = binary.Write(buf, binary.LittleEndian, int32(len(clientData)))
	buf.Write(clientData)
	return buf.Bytes(), nil
}
