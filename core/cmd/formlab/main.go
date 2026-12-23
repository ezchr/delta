// Command formlab is a local test bench for Delta's drawn forms: a tiny Bedrock server that sends
// resource packs and server forms, with Delta in front of it, so a real Java client can open each
// form and be screenshotted.
//
//	formlab -packs packA;packB -forms forms.json [-bedrock 127.0.0.1:19140] [-java 127.0.0.1:25570]
//
// With -target, formlab runs no server of its own: Delta is put in front of that Bedrock server
// (with online-mode off), for trying a real world on Java.
//
// forms.json is a list of ModalFormRequest JSON objects (each may carry a "name", and "open": the
// form each button opens, by index, -1 for none). A Java player
// who joins (offline account) is shown form N when they type "/form N" (or chat "form N");
// "/forms" lists them. Nothing here is specific to a pack or a server.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	_ "net/http/pprof"
	"os"
	"strconv"
	"strings"
	"time"

	"delta/core/host"
	"delta/core/service"

	"github.com/go-gl/mathgl/mgl32"
	"github.com/sandertv/gophertunnel/minecraft"
	"github.com/sandertv/gophertunnel/minecraft/protocol"
	"github.com/sandertv/gophertunnel/minecraft/protocol/packet"
	"github.com/sandertv/gophertunnel/minecraft/resource"
	"runtime/debug"
)

var (
	packsArg = flag.String("packs", "", "Bedrock resource pack folders or .mcpack/.zip files, ';'-separated")
	formsArg = flag.String("forms", "", "forms JSON (a list)")
	bedrock  = flag.String("bedrock", "127.0.0.1:19140", "the Bedrock server's address")
	javaAddr = flag.String("java", "127.0.0.1:25570", "Delta's Java listener")
	dataDir  = flag.String("data", "formlab-data", "Delta's data folder")
	drawn    = flag.Bool("drawn-menus", true, "draw the packs' own menu screens (false: plain dialogs, no menu fonts in the pack)")
	srvDir   = flag.String("server-dir", "", "with -target: the server's folder, whose packs are read from disk instead of downloaded")
	target   = flag.String("target", "", "an existing Bedrock server (host:port) to put Delta in front of, instead of formlab's own")
)

func main() {
	debug := flag.Bool("debug", false, "log debug records")
	pprofAddr := flag.String("pprof", "", "serve net/http/pprof here (host:port)")
	flag.Parse()
	var forms []json.RawMessage
	if *target != "" {
		*bedrock = *target
	} else if b, err := os.ReadFile(*formsArg); err != nil {
		log.Fatal(err)
	} else if err := json.Unmarshal(b, &forms); err != nil {
		log.Fatal(err)
	}
	var packs []*resource.Pack
	for _, p := range strings.Split(*packsArg, ";") {
		if p = strings.TrimSpace(p); p == "" {
			continue
		}
		pk, err := resource.ReadPath(p)
		if err != nil {
			log.Fatalf("pack %s: %v", p, err)
		}
		packs = append(packs, pk)
	}
	if *target == "" {
		l, err := minecraft.ListenConfig{AuthenticationDisabled: true, ResourcePacks: packs, TexturePacksRequired: true}.Listen("raknet", *bedrock)
		if err != nil {
			log.Fatal(err)
		}
		go serve(l, forms)
	}

	logs := host.LogQueue()
	logs.SetDebug(*debug)
	if *pprofAddr != "" {
		go func() { log.Println(http.ListenAndServe(*pprofAddr, nil)) }()
	}
	go func() {
		for range time.Tick(200 * time.Millisecond) {
			for _, r := range logs.Drain() {
				fmt.Fprintln(os.Stderr, time.Now().Format("15:04:05.000"), r.Level, r.Msg)
			}
		}
	}()
	os.MkdirAll(*dataDir, 0o755)
	cfg := service.Config{Mode: "bridge", Listen: *javaAddr, DataDir: *dataDir, MOTD: "formlab",
		Options: map[string]string{"account_mode": "offline"}}
	if *srvDir != "" {
		cfg.Options["bds_dir"] = *srvDir
	}
	if !*drawn {
		cfg.Options["drawn_menus"] = "false"
	}
	svc, err := service.StartBridge(cfg, logs, service.Overrides{
		Route: func(string, net.Addr) (string, string, error) { return *bedrock, "formlab", nil },
	})
	if err != nil {
		log.Fatal(err)
	}
	log.Printf("formlab: Bedrock on %s, Java on %s, %d forms, %d packs", *bedrock, *javaAddr, len(forms), len(packs))
	defer svc.Stop(time.Now().Add(5 * time.Second))
	select {}
}

func serve(l *minecraft.Listener, forms []json.RawMessage) {
	for {
		c, err := l.Accept()
		if err != nil {
			return
		}
		go player(c.(*minecraft.Conn), forms)
	}
}

func player(c *minecraft.Conn, forms []json.RawMessage) {
	defer c.Close()
	if err := c.StartGame(minecraft.GameData{WorldName: "formlab", PlayerPosition: mgl32.Vec3{0, 70, 0},
		WorldSpawn: protocol.BlockPos{0, 70, 0}, PlayerGameMode: 1, WorldGameMode: 1, Time: 6000,
		GameRules: []protocol.GameRule{{Name: "dodaylightcycle", Value: false}}}); err != nil {
		log.Printf("start game: %v", err)
		return
	}
	say := func(s string) {
		_ = c.WritePacket(&packet.Text{TextType: packet.TextTypeRaw, Message: s})
	}
	show := func(arg string) {
		n, err := strconv.Atoi(strings.TrimSpace(arg))
		if err != nil || n < 0 || n >= len(forms) {
			say(fmt.Sprintf("formlab: form 0..%d", len(forms)-1))
			return
		}
		_ = c.WritePacket(&packet.ModalFormRequest{FormID: uint32(n + 1), FormData: forms[n]})
	}
	for {
		pk, err := c.ReadPacket()
		if err != nil {
			return
		}
		var text string
		switch p := pk.(type) {
		case *packet.ModalFormResponse:
			data, ok := p.ResponseData.Value()
			b, err := strconv.Atoi(strings.TrimSpace(string(data)))
			if n := int(p.FormID) - 1; ok && err == nil && n >= 0 && n < len(forms) {
				var m struct{ Open []int }
				_ = json.Unmarshal(forms[n], &m)
				if b >= 0 && b < len(m.Open) && m.Open[b] >= 0 {
					show(strconv.Itoa(m.Open[b]))
				} else {
					say(fmt.Sprintf("formlab: button %d opens nothing here", b))
				}
			}
			continue
		case *packet.Text:
			text = p.Message
		case *packet.CommandRequest:
			text = strings.TrimPrefix(p.CommandLine, "/")
		default:
			continue
		}
		switch {
		case strings.HasPrefix(text, "form "):
			show(strings.TrimPrefix(text, "form "))
		case text == "forms":
			var names []string
			for i, f := range forms {
				var m struct{ Name string }
				_ = json.Unmarshal(f, &m)
				names = append(names, fmt.Sprintf("%d %s", i, m.Name))
			}
			say(strings.Join(names, ", "))
		}
	}
}

// The process keeps the packs' screens in memory, which hardly change: without this Go lets the heap
// grow to twice their size before it cleans up.
func init() {
	if os.Getenv("GOGC") == "" {
		debug.SetGCPercent(40)
	}
}
