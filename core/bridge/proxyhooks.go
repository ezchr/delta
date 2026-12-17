package bridge

import (
	"context"
	"errors"
	"fmt"
	"net"
	"slices"
	"strings"
	"time"

	"github.com/ezchr/go-mcjava/latest"
)

// Host hooks: a program that runs the bridge for a proxy (Beacon's plugin, cmd/beacon-plugin)
// learns who joins, leaves and moves, answers some commands itself (the proxy's /server, /glist,
// /ban...) and checks chat before it goes to the server. It moves players with MoveTo, kicks
// them with Kick and talks to them with Message.

// HostCommand is a command the host answers.
type HostCommand struct {
	Name string
	// Check: the host only checks it (a mute) and usually hands it back: it is not added to the
	// command tree (the server's own form stays), only run past the host first.
	Check bool
}

// Hooks are the host's hooks; each may be nil.
type Hooks struct {
	// Joined: the player is on their first server. An error refuses them (its text is shown).
	Joined func(p *Player) error
	Left   func(p *Player)
	// Switched: the player is on another server (MoveTo).
	Switched func(p *Player)
	// Command runs a command line (without /) of one of the player's HostCommands; handled false
	// sends it on to the server.
	Command func(p *Player, line string) (handled bool, lines []string, err error)
	// Complete suggests the last argument of a HostCommand line (without /).
	Complete func(p *Player, line string) []string
	// Chat checks a chat line: allow false keeps it from the server; lines are shown.
	Chat func(p *Player, msg string) (allow bool, lines []string)
}

// HostHooks are the hooks of the program running the bridge. Set before the bridge starts.
var HostHooks Hooks

// Refused is a login the host refused (banned, closed): Message is what the player reads.
type Refused struct{ Message string }

func (r *Refused) Error() string { return r.Message }

// refusedText is the host's refusal in err, if it is one.
func refusedText(err error) (string, bool) {
	var r *Refused
	if errors.As(err, &r) {
		return r.Message, true
	}
	return "", false
}

// XUID is the player's XUID on the servers.
func (p *Player) XUID() string {
	if p.xuid != "" {
		return p.xuid
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.rem != nil {
		return p.rem.conn.IdentityData().XUID
	}
	return ""
}

// Name is the player's Java name.
func (p *Player) Name() string { return p.name }

// UUID is the player's Java profile UUID.
func (p *Player) UUID() string { return fmt.Sprintf("%x", p.profile.UUID[:]) }

// Address is where the player connected from.
func (p *Player) Address() string { return javaAddress(p.jp) }

// Backend is the name of the server the player is on (Config.Route's, then MoveTo's).
func (p *Player) Backend() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.backend
}

// PlayerByName is the online player with this Java name, or nil.
func PlayerByName(name string) *Player { return playerByName(name) }

// ForEachPlayer calls f for every online player.
func ForEachPlayer(f func(p *Player)) {
	players.Range(func(_, v any) bool {
		f(v.(*Player))
		return true
	})
}

// Kick disconnects the player with reason.
func (p *Player) Kick(reason string) { p.java.Disconnect(reason) }

// SetHostCommands sets the commands the host answers for this player and resends the command
// tree.
func (p *Player) SetHostCommands(cmds []HostCommand) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.hostCmds = slices.Clone(cmds)
	p.cmds.sendTree()
}

// hostCommand reports whether the host answers this command name (p.mu held); tree: only those
// with a tree of their own (not Check).
func (p *Player) hostCommand(name string, tree bool) bool {
	name = strings.ToLower(name)
	for _, c := range p.hostCmds {
		if c.Name == name && (!tree || !c.Check) {
			return true
		}
	}
	return false
}

// hostTree adds the host's commands to t (p.mu held): each takes any arguments, suggested by
// the host (suggestHost).
func (p *Player) hostTree(t *cmdTree) {
	for _, c := range p.hostCmds {
		if c.Check || !validLiteral(c.Name) || t.hasChildNamed(0, c.Name) {
			continue
		}
		n := t.lit(0, c.Name, true)
		i := t.greedy(n, "args", true, nil)
		t.nodes[i].sugg = &suggestSource{id: "host"}
	}
}

// hostQueue runs the host's calls for a player one at a time, in order (chat lines and commands
// reach the server in the order typed), off the translator's lock.
func (p *Player) hostRun(name string, f func()) {
	p.hostOnce.Do(func() {
		p.hostQ = make(chan func(), 64)
		p.goSafe("host calls", func() {
			for {
				select {
				case f := <-p.hostQ:
					f()
				case <-p.java.Closed():
					return
				}
			}
		})
	})
	select {
	case p.hostQ <- f:
	default:
		p.log.Info("host calls: queue full, dropped", "what", name)
	}
}

// showLines shows the host's reply lines (Bedrock formatting).
func (p *Player) showLines(lines []string) {
	for _, l := range lines {
		p.Message(l)
	}
}

// runHostCommand runs a command line (without /) through the host; one it does not handle goes
// to the server. Called with p.mu held.
func (p *Player) runHostCommand(line string) {
	p.hostRun("command", func() {
		handled, lines, err := HostHooks.Command(p, line)
		if err != nil {
			p.log.Info("host command failed", "command", line, "err", err)
			handled = false // Beacon away: the server still has its own commands
		}
		p.showLines(lines)
		if handled {
			return
		}
		p.mu.Lock()
		defer p.mu.Unlock()
		if p.rem == nil {
			p.BridgeMessage("Not on the server yet.")
			return
		}
		p.runServerCommand(ampColours(line))
	})
}

// suggestHost answers a command_suggestion for a host command with the host's suggestions.
// p.mu is held; the answer is sent when the host has answered.
func (c *Commands) suggestHost(id int32, line string) {
	off := 0
	if strings.HasPrefix(line, "/") {
		off = 1
	}
	p := c.p
	p.hostRun("suggest", func() {
		vals := HostHooks.Complete(p, line[off:])
		start := strings.LastIndexByte(line, ' ') + 1
		p.mu.Lock()
		defer p.mu.Unlock()
		w := p.pk()
		w.VarInt(id)
		w.VarInt(int32(start))
		w.VarInt(int32(len(line) - start))
		w.VarInt(int32(len(vals)))
		for _, v := range vals {
			w.String(v)
			w.Bool(false)
		}
		p.send(latest.ClientboundPlayCommandSuggestions, w)
	})
}

// MoveTo moves the player to another server in place (a Java respawn into its world, as for
// /jb reconnect: no disconnect), backend being its name for the host. A java-native server
// (javaAddr set) gets a Java transfer to its address instead.
func (p *Player) MoveTo(target, backend, javaAddr string) error {
	if javaAddr != "" {
		host, port, err := net.SplitHostPort(javaAddr)
		if err != nil {
			return fmt.Errorf("java address %q: %w", javaAddr, err)
		}
		var n int
		if _, err := fmt.Sscan(port, &n); err != nil || n < 1 || n > 65535 {
			return fmt.Errorf("java address %q: bad port", javaAddr)
		}
		p.log.Info("transferring to a Java server", "server", backend, "address", javaAddr)
		p.mu.Lock()
		p.Transfer(host, n)
		p.mu.Unlock()
		return nil
	}
	// The login is made anew for the new server, as for a join there: signed for it, or not
	// signed at all for one that takes unsigned logins.
	who := p.who
	who.Backend = backend
	ctx, cancel := HostContext()
	login, err := cfg.Identity.BedrockLogin(ctx, who)
	cancel()
	if err != nil {
		p.message("§cCould not move: %s", err)
		return err
	}
	old := p.login
	p.login = login // read by the dial below, on this goroutine
	if err := p.switchTo(target); err != nil {
		p.login = old
		return err
	}
	p.mu.Lock()
	p.backend = backend
	p.who = who
	p.mu.Unlock()
	if HostHooks.Switched != nil {
		HostHooks.Switched(p)
	}
	return nil
}

// hostTimeout bounds the host calls made while a player waits.
const hostTimeout = 5 * time.Second

// HostContext is a context for one host call.
func HostContext() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), hostTimeout)
}
