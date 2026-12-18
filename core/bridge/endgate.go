package bridge

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/df-mc/go-nethernet"
	"github.com/go-jose/go-jose/v4"
	"github.com/google/uuid"
	"github.com/sandertv/gophertunnel/minecraft/protocol"
	"github.com/sandertv/gophertunnel/minecraft/protocol/login"
	"github.com/sandertv/gophertunnel/minecraft/protocol/packet"
)

// Endgate forwarding: Endstone's [proxies.endgate] (endstone.toml) makes BDS accept only logins
// signed with one forwarding key, carrying an endgate:player_info claim with the player's address.
// The format is endgate's, the proxy Endstone wrote it for, and the same Beacon signs for
// forwarding = "endstone": a token with the player's identity claims (xid, xname), a cpk, iat and
// exp, and the player info claim, signed ES384 with the forwarding key, whose base64 public key is
// the token's kid and the cpk that signs the client data. The NetherNet connection is dialed with a
// self-signed identity for that same key.
//
// The login gophertunnel builds (offline, signed with its own per-dial key) is rewritten on its way
// out: endgateConn replaces the Login packet's connection request with the endgate one. In this
// mode BDS checks the login itself, so the xuidforward hook is not needed.

// endgateInfoClaim is the claim Endstone reads the forwarded player info from.
const endgateInfoClaim = "endgate:player_info"

// LoadEndgateKey reads the forwarding private key: a P-384 key in PEM ("EC PRIVATE KEY", as
// Beacon writes endstone-forwarding.key, or PKCS#8 "PRIVATE KEY").
func LoadEndgateKey(file string) (*ecdsa.PrivateKey, error) {
	b, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	block, _ := pem.Decode(b)
	if block == nil {
		return nil, fmt.Errorf("%s is not a PEM key", file)
	}
	var key *ecdsa.PrivateKey
	switch block.Type {
	case "EC PRIVATE KEY":
		key, err = x509.ParseECPrivateKey(block.Bytes)
	case "PRIVATE KEY":
		var k any
		if k, err = x509.ParsePKCS8PrivateKey(block.Bytes); err == nil {
			var ok bool
			if key, ok = k.(*ecdsa.PrivateKey); !ok {
				err = errors.New("not an EC key")
			}
		}
	default:
		return nil, fmt.Errorf("%s holds a %q, not the private key (the .pem is the public half Endstone gets; Delta needs the private .key)", file, block.Type)
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w", file, err)
	}
	if key.Curve != elliptic.P384() {
		return nil, fmt.Errorf("%s is not a P-384 key", file)
	}
	return key, nil
}

// EndgateKeyID is the name Endstone knows the key by: its public half as base64 DER, which is
// also the body of its forwarding_key.pem.
func EndgateKeyID(key *ecdsa.PublicKey) string { return login.MarshalPublicKey(key) }

// EndgateIdentity is the provider for a server with Endstone's [proxies.endgate] enabled: the
// same derived XUID and UUID as OnlineIdentity (the same Java player stays the same BDS player
// when a server switches modes), sent in a login signed with the forwarding key.
type EndgateIdentity struct {
	Key *ecdsa.PrivateKey
	// Namespace keys the derived UUID, as OnlineIdentity's. Zero uses the default.
	Namespace uuid.UUID
}

// BedrockLogin builds the login: the derived identity, and the endgate signing for the dial.
func (e EndgateIdentity) BedrockLogin(ctx context.Context, j JavaPlayer) (*BedrockLogin, error) {
	o := OnlineIdentity{Namespace: e.Namespace}
	bl, err := o.BedrockLogin(ctx, j)
	if err != nil {
		return nil, err
	}
	// No hook: no trust secret, no SelfSignedId to match.
	bl.trustSecret, bl.selfSignedID = "", ""
	bl.endgate = &endgateLogin{Key: e.Key, Address: addressIP(j.Address)}
	return bl, nil
}

// endgateLogin is how one player's login is signed for endgate.
type endgateLogin struct {
	// Key is the forwarding key, when Delta has it (endgate_key_file). Nil when sign is set.
	Key *ecdsa.PrivateKey
	// sign, when set, has Beacon sign the login for backend instead (beacon.go).
	sign    SignFunc
	backend string
	// Address is the player's IP, without a port.
	Address string
}

type endgateCtxKey struct{}

// withEndgate passes the player's endgate signing to the NetherNet dial (gophertunnel hands the
// dial context through to DialContextIdentity).
func withEndgate(ctx context.Context, e *endgateLogin) context.Context {
	return context.WithValue(ctx, endgateCtxKey{}, e)
}

func endgateFrom(ctx context.Context) *endgateLogin {
	e, _ := ctx.Value(endgateCtxKey{}).(*endgateLogin)
	return e
}

// endgateConn is a NetherNet connection whose Login packet is rewritten for endgate. Every other
// write, and every method gophertunnel looks for (BatchHeader, ReadPacket, DisableEncryption,
// PublicKey...), is the embedded connection's.
type endgateConn struct {
	*nethernet.Conn
	e    *endgateLogin
	key  *ecdsa.PrivateKey // the connection's own key (signed by Beacon: beacon.go)
	mu   sync.Mutex
	done bool
	tr   endgateTrace
}

func (c *endgateConn) ReadPacket() ([]byte, error) {
	b, err := c.Conn.ReadPacket()
	c.tr.note("read", len(b), err)
	return b, err
}

func (c *endgateConn) Read(b []byte) (int, error) {
	n, err := c.Conn.Read(b)
	c.tr.note("read", n, err)
	return n, err
}

func (c *endgateConn) Write(b []byte) (n int, err error) {
	defer func() { c.tr.note("write", len(b), err); c.tr.ids(b, c.Conn.BatchHeader()) }()
	c.mu.Lock()
	if !c.done {
		out, found, err := rewriteLoginBatch(b, c.Conn.BatchHeader(), func(req []byte) ([]byte, error) {
			if c.e.sign != nil {
				return signedRequest(c.e, req, c.key)
			}
			return endgateRequest(c.e, req, time.Now())
		})
		if err != nil {
			c.mu.Unlock()
			return 0, fmt.Errorf("endgate login: %w", err)
		}
		if found {
			c.done = true
			c.mu.Unlock()
			if _, err := c.Conn.Write(out); err != nil {
				return 0, err
			}
			return len(b), nil
		}
	}
	c.mu.Unlock()
	return c.Conn.Write(b)
}

// rewriteLoginBatch finds a Login packet in a batch as gophertunnel's encoder writes it (header,
// compression id, compressed packets; no encryption yet at login) and replaces its connection
// request. found is false for a batch without one (RequestNetworkSettings, sent before
// compression, among them).
func rewriteLoginBatch(b, header []byte, rewrite func([]byte) ([]byte, error)) (out []byte, found bool, err error) {
	if !bytes.HasPrefix(b, header) || len(b) < len(header)+1 {
		return nil, false, nil
	}
	body := b[len(header):]
	comp, ok := packet.CompressionByID(uint16(body[0]))
	if !ok {
		return nil, false, nil
	}
	batch, err := comp.Decompress(body[1:], 64<<20)
	if err != nil {
		return nil, false, nil
	}
	var packets [][]byte
	r := bytes.NewReader(batch)
	for r.Len() > 0 {
		var n uint32
		if err := protocol.Varuint32(r, &n); err != nil || int(n) > r.Len() {
			return nil, false, nil
		}
		pk := make([]byte, n)
		_, _ = r.Read(pk)
		packets = append(packets, pk)
	}
	for i, pk := range packets {
		pr := bytes.NewReader(pk)
		var h packet.Header
		if h.Read(pr) != nil || h.PacketID != packet.IDLogin {
			continue
		}
		var login packet.Login
		if decodeLogin(&login, pr) != nil {
			return nil, false, errors.New("could not read the login packet")
		}
		if login.ConnectionRequest, err = rewrite(login.ConnectionRequest); err != nil {
			return nil, false, err
		}
		buf := bytes.NewBuffer(nil)
		_ = h.Write(buf)
		login.Marshal(protocol.NewWriter(buf, 0))
		packets[i] = buf.Bytes()
		found = true
	}
	if !found {
		return nil, false, nil
	}
	raw := bytes.NewBuffer(nil)
	for _, pk := range packets {
		var l [5]byte
		raw.Write(l[:binary.PutUvarint(l[:], uint64(len(pk)))])
		raw.Write(pk)
	}
	compressed, err := comp.Compress(raw.Bytes())
	if err != nil {
		return nil, false, err
	}
	out = append(append(append([]byte{}, header...), body[0]), compressed...)
	return out, true, nil
}

func decodeLogin(pk *packet.Login, r *bytes.Reader) (err error) {
	defer func() {
		if recover() != nil {
			err = errors.New("malformed login packet")
		}
	}()
	pk.Marshal(protocol.NewReader(r, 0, false))
	return nil
}

// endgateRequest turns the offline login request gophertunnel made into one Endstone's endgate
// accepts: the identity claims of the offline token (xid, xname, identity...) re-signed with the
// forwarding key, with the key as kid and cpk, new iat and exp, and the player info claim; the
// client data re-signed with the same key.
func endgateRequest(e *endgateLogin, offline []byte, now time.Time) ([]byte, error) {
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
	if v, ok := claims["ipt"]; !ok || string(v) == `""` {
		setClaim(claims, "ipt", "PlayFab")
	}
	kid := EndgateKeyID(&e.Key.PublicKey)
	setClaim(claims, "cpk", kid)
	setClaim(claims, "iat", now.Unix())
	setClaim(claims, "exp", now.Add(time.Hour).Unix())
	setClaim(claims, endgateInfoClaim, struct {
		Version int    `json:"version"`
		Address string `json:"address"`
	}{1, e.Address})
	payload, err := json.Marshal(claims)
	if err != nil {
		return nil, err
	}
	token, err := signES384(e.Key, payload, map[jose.HeaderKey]any{"kid": kid})
	if err != nil {
		return nil, err
	}
	// The client data, signed with the cpk's key (BDS checks it against the cpk).
	var cdPayload []byte
	if err := jwtPayloadRaw(string(clientData), &cdPayload); err != nil {
		return nil, fmt.Errorf("client data: %w", err)
	}
	cd, err := signES384(e.Key, cdPayload, map[jose.HeaderKey]any{"x5u": kid})
	if err != nil {
		return nil, err
	}
	authJSON, err := json.Marshal(struct {
		AuthenticationType uint8  `json:"AuthenticationType"`
		Token              string `json:"Token"`
	}{0, token}) // 0: a full (online) login
	if err != nil {
		return nil, err
	}
	buf := bytes.NewBuffer(nil)
	_ = binary.Write(buf, binary.LittleEndian, int32(len(authJSON)))
	buf.Write(authJSON)
	_ = binary.Write(buf, binary.LittleEndian, int32(len(cd)))
	buf.WriteString(cd)
	return buf.Bytes(), nil
}

func signES384(key *ecdsa.PrivateKey, payload []byte, headers map[jose.HeaderKey]any) (string, error) {
	signer, err := jose.NewSigner(jose.SigningKey{Key: key, Algorithm: jose.ES384}, &jose.SignerOptions{ExtraHeaders: headers})
	if err != nil {
		return "", err
	}
	sig, err := signer.Sign(payload)
	if err != nil {
		return "", err
	}
	return sig.CompactSerialize()
}

// splitLoginRequest splits a login request into its auth JSON and client data token.
func splitLoginRequest(b []byte) (auth, clientData []byte, err error) {
	read := func() ([]byte, error) {
		if len(b) < 4 {
			return nil, errors.New("login request too short")
		}
		n := int(int32(binary.LittleEndian.Uint32(b)))
		if n < 0 || len(b)-4 < n {
			return nil, errors.New("login request length out of range")
		}
		v := b[4 : 4+n]
		b = b[4+n:]
		return v, nil
	}
	if auth, err = read(); err != nil {
		return nil, nil, err
	}
	clientData, err = read()
	return auth, clientData, err
}

func jwtPayloadRaw(token string, out *[]byte) error {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return errors.New("not a JWT")
	}
	p, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(parts[1], "="))
	if err != nil {
		return err
	}
	*out = p
	return nil
}

func jwtPayload(token string, v any) error {
	var p []byte
	if err := jwtPayloadRaw(token, &p); err != nil {
		return err
	}
	return json.Unmarshal(p, v)
}

func setClaim(claims map[string]json.RawMessage, name string, v any) {
	claims[name], _ = json.Marshal(v)
}

// addressIP is the IP of a player address (host:port or a bare IP), 127.0.0.1 when there is none.
func addressIP(addr string) string {
	if host, _, err := net.SplitHostPort(addr); err == nil {
		host, _, _ = strings.Cut(host, "%")
		if ip := net.ParseIP(host); ip != nil {
			return ip.String()
		}
	}
	if ip := net.ParseIP(strings.Trim(addr, "[]")); ip != nil {
		return ip.String()
	}
	return "127.0.0.1"
}
