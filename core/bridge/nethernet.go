package bridge

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/df-mc/go-nethernet"
	"github.com/df-mc/go-nethernet/endpoint"
	"github.com/pion/webrtc/v4"
	"github.com/sandertv/gophertunnel/minecraft"
)

// NetherNet transport to this server's own BDS, for a BDS with transport=nethernet in
// server.properties. Such a BDS opens no RakNet port at all: it answers NetherNet's HTTP
// signaling on its TCP server-port (GET /v1/join, POST /v1/join/{our id} with the SDP offer)
// and then talks WebRTC (ICE + DTLS + SCTP) over UDP.
//
// Target syntax: "nethernet:host:port" (Config.Target), dialed as http://host:port.
//
// Identity: BDS refuses a NetherNet peer whose offer has no 'a=identity' attribute (signal
// error 37). It does not require that identity to come from Xbox/Minecraft's authorization
// service: a SELF-SIGNED identity (a fresh P-384 key, a JWT signed by that key with the key in
// its 'cpk' claim, and the DTLS fingerprints signed with it) is accepted, whatever online-mode
// is (verified on BDS 1.26.60.6; online-mode=true then refuses the self-signed Login itself, as
// over RakNet). This only proves "the same peer holds this
// key for this DTLS connection"; it carries no account. Who the player is still comes from the
// Bedrock Login packet (self-signed, as on RakNet) and the online-identity hook. So no Xbox
// token is needed. The identity key must be the key the Login is signed with (BDS closes the
// connection right after the Login otherwise), so gophertunnel's dialer hands it over through
// DialContextIdentity (the login's key, no token: the identity is self-signed); one key
// per connection, so the JWT's one-minute lifetime is always fresh.
//
// Loopback only: the WebRTC side gathers only loopback host candidates and no STUN/TURN
// candidates, so the connection never leaves the machine and BDS (Endstone) sees the player's
// address as 127.0.0.1 - which the online-identity hook's loopback trust check requires.

// netherNetNetwork is the gophertunnel network id the bridge registers for this transport.
const netherNetNetwork = "delta-nethernet"

// netherNetPrefix marks a NetherNet target in Config.Target.
const netherNetPrefix = "nethernet:"

// netherNetIdentityDomain is the 'idp.domain' of the self-signed identity (non-empty or the
// server rejects the assertion; "self" is what BDS itself puts in its own self-signed identity).
const netherNetIdentityDomain = "self"

func init() {
	minecraft.RegisterNetwork(netherNetNetwork, func(l *slog.Logger) minecraft.Network {
		return loopbackNetherNet{log: l}
	})
}

// netherNetURL turns the part of a target after "nethernet:" into the signaling base URL.
func netherNetURL(addr string) string {
	if strings.Contains(addr, "://") {
		return addr
	}
	if _, _, err := net.SplitHostPort(addr); err != nil {
		addr = net.JoinHostPort(strings.Trim(addr, "[]"), "19132")
	}
	return "http://" + addr
}

// loopbackWebRTC is the WebRTC API every NetherNet dial shares: loopback host candidates only.
var loopbackWebRTC = sync.OnceValue(func() *webrtc.API {
	var s webrtc.SettingEngine
	s.SetIncludeLoopbackCandidate(true)
	s.SetIPFilter(localCandidateIP)
	s.SetNetworkTypes([]webrtc.NetworkType{webrtc.NetworkTypeUDP4, webrtc.NetworkTypeUDP6})
	return webrtc.NewAPI(webrtc.WithSettingEngine(s))
})

// localCandidateIP keeps ICE on this machine. A BDS may answer without a loopback candidate (Linux
// BDS under Syri offers only its public address): a pair from a loopback socket to that address
// stalls the server's sends until other traffic wakes its socket (joins took 30+ s or timed out).
// Windows BDS (libwebrtc) also leaves loopback out and offers every adapter's
// address, including VPN and virtual ones (Radmin, VirtualBox, Teredo) where a chosen pair can
// stall, and Windows will not route from a loopback socket to those. So the one IPv4
// address of the adapter that holds the default route is allowed too, and nothing else. Traffic to
// it never leaves the host.
//
// With both offered, ICE could still settle on the loopback socket: a join under Syri paired
// loopback, then the public address, then loopback again, and the server's replies never arrived.
// So when the machine has that address, it is the only candidate; loopback is kept only for a
// machine without one.
func localCandidateIP(ip net.IP) bool {
	primary := primaryIPv4()
	if primary == nil {
		return ip.IsLoopback()
	}
	return primary.Equal(ip)
}

// primaryIPv4 is this machine's address on the default-route adapter. Connecting a UDP socket only
// selects a route; no packet is sent.
var primaryIPv4 = sync.OnceValue(func() net.IP {
	c, err := net.Dial("udp4", "192.0.2.1:9") // TEST-NET-1: any routable address picks the default route
	if err != nil {
		return nil
	}
	defer c.Close()
	if a, ok := c.LocalAddr().(*net.UDPAddr); ok && a.IP.To4() != nil && !a.IP.IsLoopback() {
		return a.IP
	}
	return nil
})

// signalingHTTP is the HTTP client for NetherNet signaling: one connection per request, closed
// with a reset (SO_LINGER 0) once the answer is read. BDS closes a signaling connection right
// after its response; finishing that close normally leaves BDS's server-port in TIME_WAIT for a
// minute, and BDS (which binds it without SO_REUSEADDR) then refuses to start again during that
// minute ("Port may be in use"). The reset ends the connection on both sides at once.
var signalingHTTP = &http.Client{
	Transport: &http.Transport{
		Proxy:             nil,
		DisableKeepAlives: true,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			c, err := (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, network, addr)
			if tc, ok := c.(*net.TCPConn); ok {
				_ = tc.SetLinger(0)
			}
			return c, err
		},
	},
	Timeout: 15 * time.Second,
}

// loopbackNetherNet is a gophertunnel Network that dials a local BDS over NetherNet.
type loopbackNetherNet struct{ log *slog.Logger }

// DialContext dials the BDS whose signaling base URL is address with a fresh self-signed
// identity. gophertunnel's dialer calls DialContextIdentity instead (the login's key).
func (n loopbackNetherNet) DialContext(ctx context.Context, address string) (net.Conn, error) {
	key, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("nethernet: identity key: %w", err)
	}
	return n.DialContextKey(ctx, address, key)
}

// DialContextIdentity is how gophertunnel dials: with the key the login is signed with, and no
// authorization-service token (the bridge logs in offline), so the identity is self-signed.
func (n loopbackNetherNet) DialContextIdentity(ctx context.Context, address, _ string, key *ecdsa.PrivateKey) (net.Conn, error) {
	if e := endgateFrom(ctx); e != nil && e.sign != nil {
		// Signed by Beacon (beacon.go): dialed with the connection's own key, which the login's
		// cpk and client data name; only the login token (or claim) comes from Beacon.
		conn, err := n.DialContextKey(ctx, address, key)
		if err != nil {
			return nil, err
		}
		nc, ok := conn.(*nethernet.Conn)
		if !ok {
			_ = conn.Close()
			return nil, fmt.Errorf("nethernet: unexpected connection type %T", conn)
		}
		return &endgateConn{Conn: nc, e: e, key: key}, nil
	}
	if e := endgateFrom(ctx); e != nil {
		// Endstone [proxies.endgate]: dialed with the forwarding key's identity, as endgate does,
		// and the login rewritten to be signed with it (endgate.go).
		conn, err := n.DialContextKey(ctx, address, e.Key)
		if err != nil {
			return nil, err
		}
		nc, ok := conn.(*nethernet.Conn)
		if !ok {
			_ = conn.Close()
			return nil, fmt.Errorf("nethernet: unexpected connection type %T", conn)
		}
		return &endgateConn{Conn: nc, e: e}, nil
	}
	return n.DialContextKey(ctx, address, key)
}

// DialContextKey dials with a self-signed identity for key, the key the Bedrock login is signed
// with: BDS closes a NetherNet connection whose identity key is not the login's key.
func (n loopbackNetherNet) DialContextKey(ctx context.Context, address string, key *ecdsa.PrivateKey) (net.Conn, error) {
	id, err := nethernet.SelfSignedIdentity(key, netherNetIdentityDomain)
	if err != nil {
		return nil, fmt.Errorf("nethernet: identity: %w", err)
	}
	log := n.log
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	d := nethernet.Dialer{
		Log:      log.With("transport", "nethernet"),
		API:      loopbackWebRTC(),
		Identity: id,
		// HTTP signaling is one request/response: every candidate goes in the offer.
		DisableTrickleICE: true,
		// BDS answers with its own (self-signed) identity; one without is accepted as well.
		AllowIdentitylessServer: true,
	}
	signaling := endpoint.ClientConfig{HTTPClient: signalingHTTP, Logger: log}.New()
	conn, err := d.DialContext(ctx, address, signaling)
	if err != nil {
		return nil, netherNetError(address, err)
	}
	return conn, nil
}

// netherNetError explains the failures a server owner can act on.
func netherNetError(address string, err error) error {
	msg := err.Error()
	switch {
	case strings.Contains(msg, "error code: 37"):
		return fmt.Errorf("nethernet %s refused the bridge's self-signed connection identity (this BDS build may want one issued by Xbox services): %w", address, err)
	case strings.Contains(msg, "connection refused"):
		return fmt.Errorf("nethernet %s: no NetherNet signaling there (is server.properties transport=nethernet and the port its server-port?): %w", address, err)
	}
	return fmt.Errorf("nethernet %s: %w", address, err)
}

// PingContext is not used: the bridge knows the server's port (no port following).
func (loopbackNetherNet) PingContext(context.Context, string) ([]byte, error) {
	return nil, errors.New("nethernet: ping not supported")
}

// Listen is not supported: the bridge only dials.
func (loopbackNetherNet) Listen(string) (minecraft.NetworkListener, error) {
	return nil, errors.New("nethernet: listen not supported")
}
