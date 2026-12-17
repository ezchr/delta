package bridge

import (
	"context"
	"crypto/ecdsa"
	"fmt"
	"log/slog"
	"net"
	"sync"
	"time"

	"github.com/sandertv/gophertunnel/minecraft"
	"github.com/sandertv/gophertunnel/minecraft/protocol/packet"
)

// Beacon's TCP servers (transport = "tcp") check Beacon's claim the same way NetherNet ones do: a
// Crossfly server with a Beacon secret refuses a login without it. tcpSignedNetwork is the TCP
// network with the login rewritten to carry the claim Beacon signed (beacon.go), as the NetherNet
// dial does (nethernet.go, endgateConn).
const tcpSignedNetwork = "delta-tcp-signed"

func init() {
	minecraft.RegisterNetwork(tcpSignedNetwork, func(l *slog.Logger) minecraft.Network { return signedTCP{} })
}

type signedTCP struct{ minecraft.TCP }

// DialContextIdentity dials the TCP network; with a login signed by Beacon in ctx, the login
// request is swapped for the signed one on its way out.
func (t signedTCP) DialContextIdentity(ctx context.Context, address, _ string, key *ecdsa.PrivateKey) (net.Conn, error) {
	c, err := t.TCP.DialContext(ctx, address)
	if err != nil {
		return nil, err
	}
	e := endgateFrom(ctx)
	if e == nil || e.sign == nil {
		return c, nil
	}
	return &signedTCPConn{Conn: c, e: e, key: key}, nil
}

// signedTCPConn is the TCP connection with its login rewritten. It keeps the TCP connection's
// transport methods (gophertunnel reads frames and the flags through them).
type signedTCPConn struct {
	net.Conn
	e    *endgateLogin
	key  *ecdsa.PrivateKey
	mu   sync.Mutex
	done bool
}

// tcpBatchHeader is the batch header a TCP frame holds (as a RakNet message does).
var tcpBatchHeader = []byte{0xfe}

func (c *signedTCPConn) Write(b []byte) (int, error) {
	c.mu.Lock()
	if !c.done {
		out, found, err := rewriteLoginBatch(b, tcpBatchHeader, func(req []byte) ([]byte, error) {
			return signedRequest(c.e, req, c.key)
		})
		if err != nil {
			c.mu.Unlock()
			return 0, fmt.Errorf("signed login: %w", err)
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

func (c *signedTCPConn) ReadPacket() ([]byte, error) {
	if r, ok := c.Conn.(packet.PacketReader); ok {
		return r.ReadPacket()
	}
	buf := make([]byte, 1<<20)
	n, err := c.Conn.Read(buf)
	return buf[:n], err
}

func (c *signedTCPConn) DisableEncryption() bool {
	d, ok := c.Conn.(packet.EncryptionDisabler)
	return ok && d.DisableEncryption()
}

func (c *signedTCPConn) DisableCompression() bool {
	d, ok := c.Conn.(packet.CompressionDisabler)
	return ok && d.DisableCompression()
}

func (c *signedTCPConn) Latency() time.Duration { return 0 }
