// Command bedbridge plays a Bedrock server from a Java client on this PC: Delta's bridge on
// localhost, logged in to the server with the owner's own Xbox account.
//
//	bedbridge [flags] <server[:port]> [flags]
//
// It listens on 127.0.0.1 only: everyone who joins plays as that account.
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"delta/core/bridge"
	"delta/core/host"
	"delta/core/service"

	"github.com/sandertv/gophertunnel/minecraft/protocol/packet"
	"golang.org/x/oauth2"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "\nbedbridge:", err)
		os.Exit(1)
	}
}

func run() error {
	home := "."
	if exe, err := os.Executable(); err == nil {
		home = filepath.Dir(exe)
	}
	port := flag.Int("port", 25565, "the port Java joins, on this PC only")
	tokenFile := flag.String("token", filepath.Join(home, "token.json"), "where the Microsoft login is kept")
	dataDir := flag.String("data", filepath.Join(home, "data"), "folder for converted packs and skins")
	view := flag.Int("view", 0, "most chunks of view distance (0: 16)")
	offline := flag.Bool("offline", false, "no Xbox login, for a server that takes offline players")
	debugLog := flag.Bool("debug", false, "log more")
	flag.Usage = func() {
		fmt.Fprintln(os.Stderr, "bedbridge [flags] <server[:port]>")
		flag.PrintDefaults()
	}
	flag.Parse()
	server := flag.Arg(0)
	if flag.NArg() > 1 { // flags after the server
		_ = flag.CommandLine.Parse(flag.Args()[1:]) // exits on an error
		if flag.NArg() > 0 {
			return fmt.Errorf("one server only, not also %q", flag.Arg(0))
		}
	}
	if server == "" {
		fmt.Print("Bedrock server (address or address:port): ")
		server, _ = bufio.NewReader(os.Stdin).ReadString('\n')
	}
	target, err := bedrockAddress(server)
	if err != nil {
		return err
	}

	ln, err := listenLocal(*port)
	if err != nil {
		return err
	}
	defer ln.Close()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	var identity bridge.IdentityProvider = bridge.OfflineIdentity{}
	if !*offline {
		src, err := xboxLogin(ctx, *tokenFile, os.Stdout)
		if err != nil {
			return err
		}
		identity = xboxIdentity{src}
	}

	if err := os.MkdirAll(*dataDir, 0o755); err != nil {
		return err
	}
	logs := host.LogQueue()
	logs.SetDebug(*debugLog)
	routes.home, routes.port = target, *port
	cfg := service.Config{Mode: "bridge", Listen: ln.Addr().String(), Bedrock: target, DataDir: *dataDir,
		MOTD: "bedbridge: " + target, MaxPlayers: 1,
		Options: map[string]string{
			"account_mode":     "offline", // the Java side: this PC only, no Mojang check
			"accept_transfers": "true",    // see transferred
		}}
	if *view > 0 {
		cfg.Options["view_distance"] = strconv.Itoa(*view)
	}
	svc, err := service.StartBridge(cfg, logs, service.Overrides{
		Identity: identity,
		Listener: ln,
		Route:    func(string, net.Addr) (string, string, error) { return withTransport(routes.pick()), "", nil },
	})
	if err != nil {
		return err
	}
	printLogs(logs)
	fmt.Printf("\nReady: in Minecraft Java, join localhost:%d (it goes to %s). Ctrl+C stops it.\n\n", *port, target)
	tick := time.NewTicker(200 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-tick.C:
			printLogs(logs)
		case <-ctx.Done():
			err := svc.Stop(time.Now().Add(5 * time.Second))
			printLogs(logs)
			return err
		}
	}
}

// printLogs prints what the bridge logged, but for two lines about its own accounts, which are
// not used here.
func printLogs(logs *host.Logs) {
	for _, r := range logs.Drain() {
		if strings.HasPrefix(r.Msg, "account_mode=offline:") || strings.HasPrefix(r.Msg, "Java listener started") {
			continue
		}
		fmt.Println(time.Now().Format("15:04:05"), r.Level, r.Msg)
	}
}

// bedrockAddress is s as host:port, 19132 when it has no port.
func bedrockAddress(s string) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", errors.New("no server given")
	}
	h, p, err := net.SplitHostPort(s)
	if err != nil {
		h, p = strings.Trim(s, "[]"), "19132"
		if strings.Contains(h, ":") && net.ParseIP(h) == nil {
			return "", fmt.Errorf("%q is not a server address (address or address:port)", s)
		}
	}
	if n, err := strconv.Atoi(p); err != nil || n < 1 || n > 65535 || h == "" || strings.ContainsAny(h, " /") {
		return "", fmt.Errorf("%q is not a server address (address or address:port)", s)
	}
	return net.JoinHostPort(h, p), nil
}

// withTransport is addr with the transport its server speaks: RakNet (UDP) when it answers a ping, else
// NetherNet when it takes TCP connections on the port. One that answers neither is tried with RakNet.
func withTransport(addr string) string {
	if strings.HasPrefix(addr, "nethernet:") {
		return addr
	}
	tcp := make(chan bool, 1)
	go func() {
		c, err := net.DialTimeout("tcp", addr, 2*time.Second)
		if err == nil {
			_ = c.Close()
		}
		tcp <- err == nil
	}()
	if answersPing(addr, 1500*time.Millisecond) || !<-tcp {
		return addr
	}
	return "nethernet:" + addr
}

// answersPing asks twice for the server list entry of a RakNet server.
func answersPing(addr string, wait time.Duration) bool {
	c, err := net.Dial("udp", addr)
	if err != nil {
		return false
	}
	defer c.Close()
	ping := append(make([]byte, 9), 0, 0xff, 0xff, 0, 0xfe, 0xfe, 0xfe, 0xfe, 0xfd, 0xfd, 0xfd, 0xfd, 0x12, 0x34, 0x56, 0x78, 0, 0, 0, 0, 0, 0, 0, 1)
	ping[0] = 1 // unconnected ping: time, magic, client id
	buf := make([]byte, 2048)
	for range 2 {
		_, _ = c.Write(ping)
		_ = c.SetReadDeadline(time.Now().Add(wait / 2))
		if n, err := c.Read(buf); err == nil && n > 0 && buf[0] == 0x1c {
			return true
		}
	}
	return false
}

// listenLocal listens on port of 127.0.0.1. Windows lets it share the port with a program that
// listens on every address, so it asks first whether somebody answers there.
func listenLocal(port int) (net.Listener, error) {
	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	taken := fmt.Errorf("port %d is already in use on this PC (a Minecraft server, or another bedbridge?): close that, or pick another port with -port %d", port, port+1)
	if c, err := net.DialTimeout("tcp", addr, 500*time.Millisecond); err == nil {
		_ = c.Close()
		return nil, taken
	}
	ln, err := net.Listen("tcp", addr)
	if errors.Is(err, syscall.EADDRINUSE) || errors.Is(err, syscall.Errno(10048)) { // WSAEADDRINUSE
		return nil, taken
	}
	return ln, err
}

// xboxIdentity logs every player in with the owner's Xbox account: name and XUID are the ones
// Microsoft signed for it.
type xboxIdentity struct{ src oauth2.TokenSource }

func (x xboxIdentity) BedrockLogin(context.Context, bridge.JavaPlayer) (*bridge.BedrockLogin, error) {
	if _, err := x.src.Token(); err != nil {
		return nil, fmt.Errorf("The Microsoft login did not work (restart bedbridge to log in again): %w", err)
	}
	return &bridge.BedrockLogin{TokenSource: x.src}, nil
}

// routes says which server the next Java connection goes to: the one from the command line, or
// the one a server just transferred the player to.
var routes router

type router struct {
	home string
	port int

	mu    sync.Mutex
	next  string
	until time.Time
}

func (r *router) pick() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	next := r.next
	r.next = ""
	if next != "" && time.Now().Before(r.until) {
		return next
	}
	return r.home
}

func (r *router) transferred(target string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.next, r.until = target, time.Now().Add(time.Minute)
}

// A server that sends its players to another one (networks do) has a Bedrock client reconnect
// there. The Java client is told to reconnect to bedbridge, which then joins the new server.
func init() {
	bridge.OnBedrock(packet.IDTransfer, func(p *bridge.Player, pk *packet.Transfer) {
		target, err := bedrockAddress(net.JoinHostPort(pk.Address, strconv.Itoa(int(pk.Port))))
		if err != nil {
			host.Log(host.Warn, "the server sent the player to an address bedbridge cannot join: %q", pk.Address)
			return
		}
		host.Log(host.Info, "the server sends the player to %s", target)
		routes.transferred(target)
		p.Transfer("127.0.0.1", routes.port)
	})
}

// The converted packs stay in memory: clean up before the heap is twice their size.
func init() {
	if os.Getenv("GOGC") == "" {
		debug.SetGCPercent(40)
	}
}
