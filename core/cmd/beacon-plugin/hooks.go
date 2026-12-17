package main

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"delta/core/bridge"
	"delta/core/host"
)

// Plugin API 2: Java players are Beacon's players too. Delta reports who joins, leaves and moves
// (players.*), runs Beacon's commands through Beacon (commands.*) and checks chat with it
// (chat.check); Beacon kicks, messages and moves them (player.kick, player.message,
// player.move). Each part needs its permission ("players", "commands"), which the owner can take
// away: without one Delta does without that part, as with plugin API 1.

// codeRefused is Beacon's error code for a player it refuses (banned, closed, not allowed).
const codeRefused = -32005

// beaconErr turns Beacon's refusal into the bridge's, so the player reads Beacon's message.
func beaconErr(err error) error {
	var ae *apiError
	if errors.As(err, &ae) && ae.Code == codeRefused {
		return &bridge.Refused{Message: ae.Message}
	}
	return err
}

// command is one of Beacon's commands (commands.list).
type command struct {
	Name  string `json:"name"`
	Check bool   `json:"check"`
}

// beaconLink is Delta's API 2 side.
type beaconLink struct {
	c        *client
	r        *router
	players  bool // permission players
	commands bool // permission commands
	// proxied: Velocity forwarding is on. The Java proxy answers /server, /send and /glist itself
	// and checks bans and mutes (HybridAuth asks Beacon), so Delta leaves those to it.
	proxied bool
	log     func(host.Level, string, ...any)
}

func call(c *client, method string, params, out any) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return c.call(ctx, method, params, out)
}

// hooks are the bridge's host hooks for Beacon.
func (b *beaconLink) hooks() bridge.Hooks {
	var h bridge.Hooks
	if b.players {
		h.Joined = func(p *bridge.Player) error {
			err := call(b.c, "players.join", map[string]any{"xuid": p.XUID(), "name": p.Name(), "uuid": p.UUID(),
				"server": p.Backend(), "address": p.Address(), "proxied": b.proxied}, nil)
			if err != nil {
				return beaconErr(err)
			}
			b.loadCommands(p)
			return nil
		}
		h.Left = func(p *bridge.Player) {
			if err := call(b.c, "players.leave", map[string]any{"xuid": p.XUID()}, nil); err != nil {
				b.log(host.Debug, "players.leave %s: %v", p.Name(), err)
			}
		}
		h.Switched = func(p *bridge.Player) {
			if err := call(b.c, "players.switch", map[string]any{"xuid": p.XUID(), "server": p.Backend()}, nil); err != nil {
				b.log(host.Warn, "players.switch %s: %v", p.Name(), err)
			}
		}
		if b.proxied {
			return b.commandHooks(h) // mutes: the proxy's
		}
		h.Chat = func(p *bridge.Player, msg string) (bool, []string) {
			var res struct {
				Allow bool     `json:"allow"`
				Lines []string `json:"lines"`
			}
			if err := call(b.c, "chat.check", map[string]any{"xuid": p.XUID(), "message": msg}, &res); err != nil {
				b.log(host.Debug, "chat.check %s: %v", p.Name(), err)
				return true, nil // Beacon away: chat goes on as without it
			}
			return res.Allow, res.Lines
		}
	}
	return b.commandHooks(h)
}

// commandHooks adds the command hooks (with the permissions players and commands).
func (b *beaconLink) commandHooks(h bridge.Hooks) bridge.Hooks {
	if b.players && b.commands {
		// Commands need the player reported first: Beacon runs them as that player.
		h.Command = func(p *bridge.Player, line string) (bool, []string, error) {
			var res struct {
				Handled bool     `json:"handled"`
				Lines   []string `json:"lines"`
			}
			err := call(b.c, "commands.run", map[string]any{"xuid": p.XUID(), "line": line}, &res)
			return res.Handled, res.Lines, err
		}
		h.Complete = func(p *bridge.Player, line string) []string {
			var res struct {
				Suggestions []string `json:"suggestions"`
			}
			_ = call(b.c, "commands.complete", map[string]any{"xuid": p.XUID(), "line": line}, &res)
			return res.Suggestions
		}
	}
	return h
}

// loadCommands gives the player Beacon's commands they may use (staff get more).
func (b *beaconLink) loadCommands(p *bridge.Player) {
	if !b.commands {
		return
	}
	var res struct {
		Commands []command `json:"commands"`
	}
	if err := call(b.c, "commands.list", map[string]any{"xuid": p.XUID()}, &res); err != nil {
		b.log(host.Warn, "commands.list %s: %v", p.Name(), err)
		return
	}
	cmds := make([]bridge.HostCommand, 0, len(res.Commands))
	for _, c := range res.Commands {
		if b.proxied && proxyCommands[strings.ToLower(c.Name)] {
			continue // the Java proxy's own
		}
		cmds = append(cmds, bridge.HostCommand{Name: strings.ToLower(c.Name), Check: c.Check})
	}
	p.SetHostCommands(cmds)
}

// proxyCommands are the commands a Java proxy (Velocity) answers itself: behind one, Delta does
// not take them for Beacon, nor complete them.
var proxyCommands = map[string]bool{"server": true, "send": true, "glist": true}

// playerByXUID is the online Java player with this XUID.
func playerByXUID(xuid string) *bridge.Player {
	var found *bridge.Player
	bridge.ForEachPlayer(func(p *bridge.Player) {
		if found == nil && p.XUID() == xuid {
			found = p
		}
	})
	return found
}

// notified handles Beacon's API 2 notifications; false for others.
func (b *beaconLink) notified(method string, params json.RawMessage) bool {
	var a struct {
		XUID   string   `json:"xuid"`
		Reason string   `json:"reason"`
		Lines  []string `json:"lines"`
		Server string   `json:"server"`
	}
	switch method {
	case "player.kick", "player.message", "player.move":
	default:
		return false
	}
	if json.Unmarshal(params, &a) != nil {
		return true
	}
	p := playerByXUID(a.XUID)
	if p == nil {
		b.log(host.Debug, "%s: no player %s here", method, a.XUID)
		return true
	}
	switch method {
	case "player.kick":
		b.log(host.Info, "Beacon kicked %s: %s", p.Name(), a.Reason)
		p.Kick(a.Reason)
	case "player.message":
		for _, l := range a.Lines {
			p.Message(l)
		}
	case "player.move":
		b.move(p, a.Server)
	}
	return true
}

// move moves a player to a server Beacon named: in place to one Delta serves, by a Java transfer
// to a java-native one with a java-address.
func (b *beaconLink) move(p *bridge.Player, server string) {
	be, served, ok := b.r.lookup(server)
	switch {
	case !ok:
		p.Message("§cThere is no server " + server + ".")
		return
	case be.JavaNative && be.JavaAddress != "":
		if err := p.MoveTo("", be.Name, be.JavaAddress); err != nil {
			p.Message("§c" + err.Error())
		}
		return
	case !served:
		p.Message("§c" + be.Name + " is not open to Java players here.")
		return
	}
	t, err := be.target()
	if err != nil {
		p.Message("§c" + err.Error())
		return
	}
	b.log(host.Info, "moving %s to %s", p.Name(), be.Name)
	if err := p.MoveTo(t, be.Name, ""); err != nil {
		b.log(host.Info, "move of %s to %s failed: %v", p.Name(), be.Name, err)
	}
}

// lookup finds a backend by name: whether Delta serves it, and whether Beacon has it at all.
func (r *router) lookup(name string) (backend, bool, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if b, ok := r.backends[strings.ToLower(name)]; ok {
		return b, true, true
	}
	i := slices.IndexFunc(r.all, func(b backend) bool { return strings.EqualFold(b.Name, name) })
	if i < 0 {
		return backend{}, false, false
	}
	return r.all[i], false, true
}
