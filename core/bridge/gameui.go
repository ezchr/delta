package bridge

import (
	"archive/zip"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/sandertv/gophertunnel/minecraft/resource"
)

// The game's own UI files ([core.options] game_ui). Servers' screens build on them (the game's
// buttons, scrolling panels, dialog frame); Bedrock players have them in their game, a server has
// not. When a server's pack has screens and the folder is not there, it is fetched once from
// Mojang's own bedrock-samples release into the data folder's game_ui. Of the release's zip only
// the UI part is read (HTTP ranges), about a tenth of it.

const (
	gameUIVersion = "v1.26.70.3"
	gameUIURL     = "https://github.com/Mojang/bedrock-samples/releases/download/" + gameUIVersion + "/bedrock-samples-" + gameUIVersion + "-full.zip"
	gameUITimeout = 40 * time.Second // one request (a megabyte)
)

var (
	gameUIFetch bool // game_ui is not set and not there: fetch it when it is needed
	gameUIOnce  sync.Mutex
)

// ensureGameUI fetches the game's UI files when one of packs has screens of its own and they are
// missing. A failure is logged once; the screens are then laid out without them.
func ensureGameUI(packs []*resource.Pack) {
	gameUIOnce.Lock()
	defer gameUIOnce.Unlock()
	if !gameUIFetch || !formDrawOn || cfg.Log == nil {
		return
	}
	need := false
	for _, p := range packs {
		for _, n := range []string{"ui/server_form.json", "ui/npc_interact_screen.json", "ui/hud_screen.json", "ui/scoreboards.json"} {
			if b, err := p.ReadFile(n); err == nil && len(b) > 0 {
				need = true
			}
		}
	}
	if !need {
		return
	}
	gameUIFetch = false
	dir := filepath.Join(cfg.DataDir, "game_ui")
	start := time.Now()
	cfg.Log.Info("the server's pack draws its own screens: fetching the game's UI files they build on from Mojang's bedrock-samples (under the Minecraft EULA; game_ui = \"off\" turns this off)", "version", gameUIVersion, "to", dir)
	n, err := fetchGameUI(gameUIURL, dir)
	if err != nil {
		cfg.Log.Warn("game_ui: fetching the game's UI files failed, menus are laid out without them (put bedrock-samples' resource_pack folder there by hand, or restart to try again)", "dir", dir, "err", err)
		return
	}
	cfg.Log.Info("game_ui: ready", "files", n, "took", time.Since(start).Round(time.Millisecond))
	setGameUI(dir, cfg.Log)
}

// gameUIWanted reports whether a file of resource_pack/ is one the screens need.
func gameUIWanted(n string) bool {
	return n == "manifest.json" || n == "texts/en_US.lang" || strings.HasPrefix(n, "ui/") || strings.HasPrefix(n, "textures/ui/") ||
		strings.HasPrefix(n, "textures/gui/") || strings.HasPrefix(n, "font/")
}

// fetchGameUI writes the UI files of the bedrock-samples zip at url to dir (whole or not at all)
// and gives their number.
func fetchGameUI(url, dir string) (int, error) {
	r, err := openRemote(&http.Client{Timeout: gameUITimeout}, url)
	if err != nil {
		return 0, err
	}
	zr, err := zip.NewReader(r, r.size)
	if err != nil {
		return 0, err
	}
	tmp := dir + ".part"
	if err := os.RemoveAll(tmp); err != nil {
		return 0, err
	}
	defer os.RemoveAll(tmp)
	const root = "resource_pack/"
	n := 0
	for _, f := range zr.File {
		i := strings.Index(f.Name, root)
		if i < 0 || f.FileInfo().IsDir() || i > 0 && f.Name[i-1] != '/' {
			continue
		}
		name := f.Name[i+len(root):]
		if !gameUIWanted(name) {
			continue
		}
		if !filepath.IsLocal(filepath.FromSlash(name)) || f.UncompressedSize64 > 64<<20 {
			return 0, fmt.Errorf("unexpected file %q", f.Name)
		}
		if err := extractTo(f, filepath.Join(tmp, filepath.FromSlash(name))); err != nil {
			return 0, err
		}
		n++
	}
	if _, err := os.Stat(filepath.Join(tmp, "ui", "server_form.json")); err != nil {
		return 0, errors.New("the download has no ui/server_form.json")
	}
	if err := os.Rename(tmp, dir); err != nil {
		return 0, err
	}
	return n, nil
}

func extractTo(f *zip.File, to string) error {
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		return err
	}
	in, err := f.Open()
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(to)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// remoteFile reads a file over HTTP in blocks, keeping the last few.
type remoteFile struct {
	c     *http.Client
	url   string
	size  int64
	order []int64
	block map[int64][]byte
}

const remoteBlock = 1 << 20

func openRemote(c *http.Client, url string) (*remoteFile, error) {
	r := &remoteFile{c: c, url: url, block: map[int64][]byte{}}
	resp, err := r.get(0, 0)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	cr := resp.Header.Get("Content-Range")
	if _, err := fmt.Sscanf(cr[strings.LastIndexByte(cr, '/')+1:], "%d", &r.size); err != nil || r.size <= 0 {
		return nil, fmt.Errorf("no size in Content-Range %q", cr)
	}
	return r, nil
}

func (r *remoteFile) get(from, to int64) (*http.Response, error) {
	req, err := http.NewRequest(http.MethodGet, r.url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", from, to))
	resp, err := r.c.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusPartialContent {
		resp.Body.Close()
		return nil, fmt.Errorf("%s answered %s", req.URL.Host, resp.Status)
	}
	return resp, nil
}

func (r *remoteFile) load(i int64) ([]byte, error) {
	if b, ok := r.block[i]; ok {
		return b, nil
	}
	from := i * remoteBlock
	to := min(from+remoteBlock, r.size) - 1
	var b []byte
	var err error
	for try := 0; try < 3; try++ {
		var resp *http.Response
		if resp, err = r.get(from, to); err != nil {
			continue
		}
		b = make([]byte, to-from+1)
		_, err = io.ReadFull(resp.Body, b)
		resp.Body.Close()
		if err == nil {
			break
		}
	}
	if err != nil {
		return nil, err
	}
	if len(r.order) >= 8 {
		delete(r.block, r.order[0])
		r.order = r.order[1:]
	}
	r.block[i] = b
	r.order = append(r.order, i)
	return b, nil
}

func (r *remoteFile) ReadAt(p []byte, off int64) (int, error) {
	n := 0
	for n < len(p) {
		if off >= r.size {
			return n, io.EOF
		}
		b, err := r.load(off / remoteBlock)
		if err != nil {
			return n, err
		}
		k := copy(p[n:], b[off%remoteBlock:])
		n += k
		off += int64(k)
	}
	return n, nil
}
