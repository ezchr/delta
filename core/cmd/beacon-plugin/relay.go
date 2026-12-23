package main

import (
	"bufio"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"delta/core/builtin"
	"delta/core/host"
	"delta/core/inproc"
)

// connect = "beacon" ([plugins.delta]): Delta does not log players in to the servers itself but
// opens each one's Bedrock connection into Beacon (plugin API 3, player.open), as Geyser does
// behind Velocity. Beacon's relay then serves them as it serves Bedrock players: servers and
// switches, packs, commands, moderation, and every other plugin's events. It is what the built-in
// mode does, with a loopback connection in place of the in-memory one.

// maxBatch is the largest packet batch taken from Beacon.
const maxBatch = 64 << 20

// runThroughBeacon runs the Java listener until ctx is done.
func runThroughBeacon(ctx context.Context, stop context.CancelFunc, c *client, hello helloResult, addr, secret string, logs *host.Logs) error {
	if hello.APIVersion < 3 {
		return fmt.Errorf(`connect = "beacon" needs a Beacon with plugin API 3; this one has %d: update Beacon or take the setting out`, hello.APIVersion)
	}
	d := &door{notify: c.notify, addr: addr, secret: secret, logs: logs, transfers: map[string]func(string) error{}}
	c.onRequest = d.request
	inst, err := builtin.Start(builtin.Options{Settings: hello.Config, Backends: builtinBackends(hello.Backends),
		DataDir: os.Getenv("BEACON_PLUGIN_DATA"), Version: version, Accept: d.accept, Log: slog.New(beaconLog{c})})
	if err != nil {
		return err
	}
	c.onNotify = func(method string, params json.RawMessage) {
		switch method {
		case "backends.changed":
			var p struct {
				Backends []backend `json:"backends"`
			}
			if json.Unmarshal(params, &p) == nil {
				inst.SetBackends(builtinBackends(p.Backends))
			}
		case "shutdown":
			stop()
		}
	}
	go func() {
		<-c.closed
		stop() // Beacon went away: stop too (it starts us again)
	}()
	<-ctx.Done()
	err = inst.Stop(time.Now().Add(8 * time.Second))
	flushLogs(c, logs)
	return err
}

func builtinBackends(list []backend) []builtin.Backend {
	out := make([]builtin.Backend, 0, len(list))
	for _, b := range list {
		out = append(out, builtin.Backend{Name: b.Name, JavaNative: b.JavaNative, JavaAddress: b.JavaAddress})
	}
	return out
}

// door opens the players' connections into Beacon.
type door struct {
	addr, secret string
	logs         *host.Logs
	notify       func(method string, params any) error
	next         atomic.Uint64
	mu           sync.Mutex
	transfers    map[string]func(address string) error // by connection
}

// accept joins Beacon's end of a player's in-memory connection to one over the loopback.
func (d *door) accept(p *inproc.Conn) {
	defer p.Close()
	id := strconv.FormatUint(d.next.Add(1), 10)
	pl := p.Player
	if pl == nil {
		pl = &inproc.Player{}
	}
	c, r, err := d.open(id, pl)
	if err != nil {
		d.logs.Add(host.Warn, "%s could not be connected to Beacon: %v", pl.Name, err)
		return
	}
	defer c.Close()
	if pl.JavaTransfer != nil {
		d.mu.Lock()
		d.transfers[id] = pl.JavaTransfer
		d.mu.Unlock()
		defer func() {
			d.mu.Lock()
			delete(d.transfers, id)
			d.mu.Unlock()
		}()
		if pl.Ping != nil {
			gone := make(chan struct{})
			defer close(gone)
			go d.reportPing(id, pl.Ping, gone)
		}
	}
	go func() {
		defer c.Close()
		var out []byte
		for {
			b, err := p.ReadPacket()
			if err != nil {
				return
			}
			out = append(binary.BigEndian.AppendUint32(out[:0], uint32(len(b))), b...)
			if _, err := c.Write(out); err != nil {
				return
			}
		}
	}()
	var head [4]byte
	for {
		if _, err := io.ReadFull(r, head[:]); err != nil {
			return
		}
		n := binary.BigEndian.Uint32(head[:])
		if n > maxBatch {
			d.logs.Add(host.Error, "a batch of %d bytes from Beacon: %s disconnected", n, pl.Name)
			return
		}
		b := make([]byte, n)
		if _, err := io.ReadFull(r, b); err != nil {
			return
		}
		if _, err := p.Write(b); err != nil {
			return
		}
	}
}

// reportPing tells Beacon the player's round trip to Delta (player.ping) as it changes: the connection
// Beacon has is a loopback one. An older Beacon ignores it.
func (d *door) reportPing(id string, ping func() time.Duration, gone <-chan struct{}) {
	t := time.NewTicker(2 * time.Second)
	defer t.Stop()
	last := int64(0)
	for {
		select {
		case <-gone:
			return
		case <-t.C:
		}
		ms := ping().Milliseconds()
		if ms == 0 && ping() > 0 {
			ms = 1
		}
		if ms != last && d.notify("player.ping", map[string]any{"connection": id, "ms": ms}) == nil {
			last = ms
		}
	}
}

func (d *door) open(id string, pl *inproc.Player) (net.Conn, *bufio.Reader, error) {
	c, err := net.DialTimeout("tcp", d.addr, 10*time.Second)
	if err != nil {
		return nil, nil, err
	}
	a := map[string]any{"secret": d.secret, "name": pl.Name, "address": pl.Address, "server": pl.Server, "edition": "java", "proxied": pl.JavaProxied}
	if pl.JavaTransfer != nil {
		a["connection"] = id
	}
	raw, _ := json.Marshal(a)
	line, _ := json.Marshal(wireMsg{JSONRPC: "2.0", ID: json.RawMessage("1"), Method: "player.open", Params: raw})
	r := bufio.NewReaderSize(c, 64<<10)
	_ = c.SetDeadline(time.Now().Add(10 * time.Second))
	var m wireMsg
	if _, err = c.Write(append(line, '\n')); err == nil {
		if line, err = r.ReadBytes('\n'); err == nil {
			if err = json.Unmarshal(line, &m); err == nil && m.Error != nil {
				err = errors.New(m.Error.Message)
			}
		}
	}
	if err != nil {
		_ = c.Close()
		return nil, nil, err
	}
	_ = c.SetDeadline(time.Time{})
	return c, r, nil
}

// request answers Beacon's player.transfer: a move to a server that speaks Java itself.
func (d *door) request(method string, params json.RawMessage) error {
	if method != "player.transfer" {
		return errors.New("no method " + method)
	}
	var a struct {
		Connection string `json:"connection"`
		Address    string `json:"address"`
	}
	if err := json.Unmarshal(params, &a); err != nil {
		return err
	}
	d.mu.Lock()
	move := d.transfers[a.Connection]
	d.mu.Unlock()
	if move == nil {
		return errors.New("that player has left")
	}
	return move(a.Address)
}

// beaconLog sends log lines to Beacon's log.
type beaconLog struct{ c *client }

func (beaconLog) Enabled(context.Context, slog.Level) bool { return true }
func (h beaconLog) Handle(_ context.Context, r slog.Record) error {
	level := "info"
	switch {
	case r.Level < slog.LevelInfo:
		level = "debug"
	case r.Level >= slog.LevelError:
		level = "error"
	case r.Level >= slog.LevelWarn:
		level = "warn"
	}
	return h.c.notify("log", map[string]any{"level": level, "msg": r.Message})
}
func (h beaconLog) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h beaconLog) WithGroup(string) slog.Handler      { return h }
