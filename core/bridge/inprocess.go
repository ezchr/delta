package bridge

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"strings"
	"time"

	"delta/core/inproc"

	"github.com/google/uuid"
	"github.com/sandertv/gophertunnel/minecraft"
)

// Built into Beacon (package builtin): a player's Bedrock connection is not dialed to a server but
// handed to Beacon's relay in the same process, through an in-memory connection (package inproc).
// Beacon's relay then logs the player in to its servers with its own forwarding, and moves them
// between servers as it moves Bedrock players. The target of such a player is "beacon:<server>".

// inProcessPrefix starts a target that goes to Beacon's relay in this process.
const inProcessPrefix = "beacon:"

// inProcessNetwork is gophertunnel's network for in-process targets.
const inProcessNetwork = "delta-inproc"

// InProcessAccept, set by the program Delta is built into, takes Beacon's end of a player's
// in-memory connection and serves it (on its own goroutine). nil: no in-process targets.
var InProcessAccept func(c *inproc.Conn)

// InProcessJavaProxied is set when the Java players come through a Java proxy (Velocity
// forwarding): Beacon then leaves /server, /send, /glist, bans and mutes to that proxy.
var InProcessJavaProxied bool

// errNoHost is a dial to "beacon:" with nothing to take it.
var errNoHost = errors.New("Delta is not built into Beacon here")

type inProcessCtxKey struct{}

func init() {
	minecraft.RegisterNetwork(inProcessNetwork, func(*slog.Logger) minecraft.Network { return inProcessNet{} })
}

type inProcessNet struct{}

// DialContext makes the pipe and hands Beacon its end.
func (inProcessNet) DialContext(ctx context.Context, address string) (net.Conn, error) {
	accept := InProcessAccept
	if accept == nil {
		return nil, errNoHost
	}
	pl, _ := ctx.Value(inProcessCtxKey{}).(*inproc.Player)
	if pl == nil {
		pl = &inproc.Player{}
	}
	if pl.Server == "" {
		pl.Server, _, _ = strings.Cut(address, ":")
	}
	var remote net.Addr
	if a, err := net.ResolveTCPAddr("tcp", pl.Address); err == nil {
		remote = a
	}
	client, server := inproc.Pipe(remote, pl)
	goSafe("beacon in-process accept", func() { accept(server) }, func(any) { _ = server.Close() })
	return client, nil
}

func (inProcessNet) PingContext(context.Context, string) ([]byte, error) { return nil, errNoHost }
func (inProcessNet) Listen(string) (minecraft.NetworkListener, error)    { return nil, errNoHost }

// inProcessContext carries what Beacon is told about the player to the dial.
func (p *Player) inProcessContext(ctx context.Context, server string) context.Context {
	pl := &inproc.Player{Server: server, Name: p.name, Address: p.who.Address, JavaProxied: InProcessJavaProxied,
		JavaTransfer: func(address string) error { return p.MoveTo("", server, address) },
		Ping: func() time.Duration {
			p.mu.Lock()
			defer p.mu.Unlock()
			return p.ping.java
		}}
	return context.WithValue(ctx, inProcessCtxKey{}, pl)
}

// InProcessIdentity is the provider when built into Beacon: the derived identity (as
// OnlineIdentity and SignedIdentity: the same XUID and UUID as Delta as a plugin), as an offline
// login that Beacon trusts because it never leaves the process.
type InProcessIdentity struct {
	Namespace uuid.UUID
}

func (s InProcessIdentity) BedrockLogin(ctx context.Context, j JavaPlayer) (*BedrockLogin, error) {
	bl, err := OnlineIdentity{Namespace: s.Namespace}.BedrockLogin(ctx, j)
	if err != nil {
		return nil, err
	}
	bl.trustSecret, bl.selfSignedID = "", ""
	bl.inProcess = true
	return bl, nil
}
