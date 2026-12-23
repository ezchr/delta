// Package inproc is an in-memory packet connection: Delta built into Beacon gives each Java
// player's Bedrock side to Beacon's relay through one, inside the one process, with no socket,
// no encryption and no compression. Each Write is one packet batch and each ReadPacket returns one,
// as on NetherNet. The connection's ends satisfy gophertunnel's optional transport interfaces
// (packet.BatchHeaderer, packet.EncryptionDisabler, packet.PacketReader,
// packet.CompressionDisabler), so neither side wraps the batches.
package inproc

import (
	"errors"
	"io"
	"net"
	"os"
	"sync"
	"time"
)

// Player is what Delta tells Beacon about the Java player behind a connection. Beacon trusts it:
// only code in Beacon's own process can make a Conn.
type Player struct {
	// Server is the server the player asked for (by address, port or local address).
	Server string
	// Name and Address are the Java player's name and where they connected from (ip:port).
	Name, Address string
	// JavaProxied: the player came through a Java proxy (Velocity forwarding), which answers
	// /server, /send and /glist itself and checks bans and mutes itself.
	JavaProxied bool
	// JavaTransfer, when set, sends the Java player to a Java server (host:port) with a Java
	// transfer: for servers that speak Java themselves (java-native).
	JavaTransfer func(address string) error
	// Ping is the Java client's round trip to Delta, 0 while not measured.
	Ping func() time.Duration
}

// Addr is the address of an end of an in-memory connection.
type Addr string

func (a Addr) Network() string { return "inproc" }
func (a Addr) String() string  { return string(a) }

// queueLen is how many batches may wait unread before Write blocks.
const queueLen = 512

type pipe struct {
	done chan struct{}
	once sync.Once
}

func (p *pipe) close() { p.once.Do(func() { close(p.done) }) }

// Conn is one end. Close closes both ends; batches already written stay readable.
type Conn struct {
	p             *pipe
	in, out       chan []byte
	local, remote net.Addr
	// Player is set on Beacon's end (Pipe's server end).
	Player *Player

	mu       sync.Mutex
	rd       time.Time
	rdChange chan struct{}
	pending  []byte // the rest of a batch read with Read
}

// Pipe makes a connected pair: client is Delta's end, server is Beacon's. remote is the address
// Beacon sees the player at (the Java player's own).
func Pipe(remote net.Addr, p *Player) (client, server *Conn) {
	pp := &pipe{done: make(chan struct{})}
	a, b := make(chan []byte, queueLen), make(chan []byte, queueLen)
	if remote == nil {
		remote = Addr("delta")
	}
	client = &Conn{p: pp, in: a, out: b, local: Addr("delta"), remote: Addr("beacon"), rdChange: make(chan struct{})}
	server = &Conn{p: pp, in: b, out: a, local: Addr("beacon"), remote: remote, Player: p, rdChange: make(chan struct{})}
	return client, server
}

// ReadPacket returns the next batch.
func (c *Conn) ReadPacket() ([]byte, error) {
	for {
		select {
		case b := <-c.in:
			return b, nil
		default:
		}
		c.mu.Lock()
		rd, change := c.rd, c.rdChange
		c.mu.Unlock()
		var timeout <-chan time.Time
		if !rd.IsZero() {
			d := time.Until(rd)
			if d <= 0 {
				return nil, os.ErrDeadlineExceeded
			}
			t := time.NewTimer(d)
			timeout = t.C
			defer t.Stop()
		}
		select {
		case b := <-c.in:
			return b, nil
		case <-c.p.done:
			select {
			case b := <-c.in: // written before the close
				return b, nil
			default:
				return nil, net.ErrClosed
			}
		case <-timeout:
			return nil, os.ErrDeadlineExceeded
		case <-change: // the deadline moved: look again
		}
	}
}

// Read reads a batch as a stream (for code that does not use ReadPacket).
func (c *Conn) Read(b []byte) (int, error) {
	if len(c.pending) == 0 {
		pk, err := c.ReadPacket()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return 0, io.EOF
			}
			return 0, err
		}
		c.pending = pk
	}
	n := copy(b, c.pending)
	c.pending = c.pending[n:]
	return n, nil
}

// Write sends one batch (copied: the caller may reuse b).
func (c *Conn) Write(b []byte) (int, error) {
	select {
	case <-c.p.done:
		return 0, net.ErrClosed
	default:
	}
	cp := append([]byte(nil), b...)
	select {
	case c.out <- cp:
		return len(b), nil
	case <-c.p.done:
		return 0, net.ErrClosed
	}
}

func (c *Conn) Close() error         { c.p.close(); return nil }
func (c *Conn) LocalAddr() net.Addr  { return c.local }
func (c *Conn) RemoteAddr() net.Addr { return c.remote }

func (c *Conn) SetDeadline(t time.Time) error { return c.SetReadDeadline(t) }
func (c *Conn) SetReadDeadline(t time.Time) error {
	c.mu.Lock()
	c.rd = t
	close(c.rdChange)
	c.rdChange = make(chan struct{})
	c.mu.Unlock()
	return nil
}
func (c *Conn) SetWriteDeadline(time.Time) error { return nil }

// Closed is closed once the connection is.
func (c *Conn) Closed() <-chan struct{} { return c.p.done }

// The transport's options for gophertunnel's packet encoder and decoder, and Beacon's relay.
func (c *Conn) BatchHeader() []byte      { return nil }  // batches are framed by the pipe
func (c *Conn) DisableEncryption() bool  { return true } // nothing leaves the process
func (c *Conn) DisableCompression() bool { return true }

// InProcess marks a connection made inside Beacon's process (Beacon trusts its login).
func (c *Conn) InProcess() bool { return true }
