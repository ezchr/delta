package javapack

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
	"weak"

	"github.com/ezchr/delta/bedrockpack/jsonui"
)

// Drawn screens on Perlin's jsonui (github.com/theperlinproject/jsonui, MIT): the screen is laid
// out by delta-jsonui, a small C++ helper run as a subprocess (jsonui-helper/), and its laid-out
// control tree comes back as JSON and becomes the same controls the Go engine makes, so the rest
// of the drawing (engineConv, emit) is shared. Delta's binaries stay pure Go. Without the helper,
// or when it fails, the Go engine (bedrockpack/jsonui) lays the screen out, as before.
//
// The helper is looked for at $DELTA_JSONUI_HELPER, then next to the running executable, then in
// plugins/delta/ under the working directory. The game's fonts (font/default8.png, glyph pages:
// `delta-jsonui --extract-fonts <vanilla pack> <dir>`) are read from $DELTA_JSONUI_FONTS or
// jsonui-fonts/ beside the helper. DELTA_JSONUI=off turns the helper off.

// JSONUILog reports the helper's state and failures (the standard logger by default).
var JSONUILog = func(msg string) { log.Println(msg) }

const jsonuiHelperName = "delta-jsonui"

type perlinProc struct {
	mu   sync.Mutex
	cmd  *exec.Cmd
	in   io.WriteCloser
	out  *bufio.Reader
	key  string // the pack set loaded
	used time.Time
}

var perlinState struct {
	mu     sync.Mutex
	path   string
	fonts  string
	looked bool
	off    bool // missing or broken: the Go engine lays out
	procs  map[string]*perlinProc
	idle   bool // perlinIdle runs
	warned map[string]bool
}

// perlinWarn logs a message once.
func perlinWarn(key, msg string) {
	perlinState.mu.Lock()
	if perlinState.warned == nil {
		perlinState.warned = map[string]bool{}
	}
	seen := perlinState.warned[key]
	perlinState.warned[key] = true
	perlinState.mu.Unlock()
	if !seen {
		JSONUILog("delta: jsonui helper: " + msg)
	}
}

// perlinFind is the helper's path and the fonts folder ("" when there is no helper).
func perlinFind() (string, string) {
	perlinState.mu.Lock()
	defer perlinState.mu.Unlock()
	if perlinState.looked {
		if perlinState.off {
			return "", ""
		}
		return perlinState.path, perlinState.fonts
	}
	perlinState.looked = true
	if v := strings.ToLower(os.Getenv("DELTA_JSONUI")); v == "off" || v == "0" || v == "false" || v == "go" {
		perlinState.off = true
		JSONUILog("delta: jsonui helper off (DELTA_JSONUI): drawn screens use the Go engine")
		return "", ""
	}
	name := jsonuiHelperName
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	var cands []string
	if p := os.Getenv("DELTA_JSONUI_HELPER"); p != "" {
		cands = append(cands, p)
	}
	if exe, err := os.Executable(); err == nil {
		cands = append(cands, filepath.Join(filepath.Dir(exe), name))
	}
	cands = append(cands, filepath.Join("plugins", "delta", name), name)
	for _, c := range cands {
		if st, err := os.Stat(c); err == nil && !st.IsDir() {
			abs, _ := filepath.Abs(c)
			perlinState.path = abs
			break
		}
	}
	if perlinState.path == "" {
		perlinState.off = true
		JSONUILog(fmt.Sprintf("delta: jsonui helper %s not found (looked at %s): drawn screens use the Go engine", name, strings.Join(cands, ", ")))
		return "", ""
	}
	fonts := os.Getenv("DELTA_JSONUI_FONTS")
	if fonts == "" {
		fonts = filepath.Join(filepath.Dir(perlinState.path), "jsonui-fonts")
	}
	if _, err := os.Stat(filepath.Join(fonts, "font", "default8.png")); err == nil {
		perlinState.fonts = fonts
	} else {
		JSONUILog("delta: jsonui helper: no game fonts at " + fonts + " (font/default8.png): text is measured with fallback fonts")
	}
	JSONUILog("delta: jsonui helper " + perlinState.path)
	return perlinState.path, perlinState.fonts
}

// perlinDisable turns the helper off after a failure it cannot recover from.
func perlinDisable(why string) {
	perlinState.mu.Lock()
	perlinState.off = true
	perlinState.mu.Unlock()
	JSONUILog("delta: jsonui helper failed, drawn screens use the Go engine from now on: " + why)
}

// perlinCacheDir is where the packs are written out for the helper.
func perlinCacheDir() string {
	if d := os.Getenv("DELTA_JSONUI_CACHE"); d != "" {
		return d
	}
	if d, err := os.UserCacheDir(); err == nil {
		return filepath.Join(d, "delta", "jsonui")
	}
	return filepath.Join(os.TempDir(), "delta-jsonui")
}

// perlinPackDir writes the files of a pack the helper reads (ui, textures, fonts, texts) to a
// folder of its own, once per pack content.
func perlinPackDir(s *Source) (string, error) {
	w := weak.Make(s)
	if d, ok := perlinDirs.Load(w); ok {
		return d.(string), nil // written already (a Source does not change)
	}
	d, err := perlinWritePack(s)
	if err == nil {
		if _, had := perlinDirs.LoadOrStore(w, d); !had {
			runtime.AddCleanup(s, func(w weak.Pointer[Source]) { perlinDirs.Delete(w) }, w)
		}
	}
	return d, err
}

// perlinDirs are the folders the packs were written to, by Source (held weakly: a Source that
// nothing else uses is freed).
var perlinDirs sync.Map

// commonToggleBag is where the game's common.toggle says every toggle is on.
var commonToggleBag = regexp.MustCompile(`("\$toggle_property_bag\|default"\s*:\s*\{\s*"#toggle_state"\s*:\s*)true\b`)

// perlinToggleDefault has common.toggle start in its toggle_default_state. The game sets a toggle
// to that when it is made, over the property bag; the helper reads the property bag alone, so
// every toggle no binding answers for was on (a pack's "hide the clock" switch).
func perlinToggleDefault(ui []byte) []byte {
	return commonToggleBag.ReplaceAll(ui, []byte(`${1}"$$toggle_default_state"`))
}

func perlinWritePack(s *Source) (string, error) {
	h := sha256.New()
	fmt.Fprint(h, "toggles\x00") // changes with what is changed in the files below
	fmt.Fprintf(h, "%s\x00%s\x00%s\x00%d\x00", s.UUID, s.Version, s.Name, s.Len())
	var names []string
	for _, pre := range []string{"ui/", "textures/", "font/", "texts/"} {
		names = append(names, s.Files(pre)...)
	}
	size := 0
	for _, n := range names {
		b, _ := s.File(n)
		size += len(b)
		fmt.Fprintf(h, "%s\x00%d\x00", s.OwnName(n), len(b))
	}
	dir := filepath.Join(perlinCacheDir(), hex.EncodeToString(h.Sum(nil))[:24])
	if _, err := os.Stat(filepath.Join(dir, ".done")); err == nil {
		return dir, nil
	}
	tmp := dir + ".tmp" + strconv.Itoa(os.Getpid())
	os.RemoveAll(tmp)
	for _, n := range names {
		if strings.HasPrefix(n, "textures/") && !perlinTextureFile(n) {
			continue
		}
		b, _ := s.File(n)
		// The pack's own spelling: the helper finds a path in another case only when the exact
		// one is missing, as the game does.
		p := filepath.Join(tmp, filepath.FromSlash(s.OwnName(n)))
		if !strings.HasPrefix(p, tmp) {
			continue
		}
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return "", err
		}
		if n == "ui/ui_common.json" {
			b = perlinToggleDefault(b)
		}
		if err := os.WriteFile(p, b, 0o644); err != nil {
			return "", err
		}
	}
	if err := os.MkdirAll(tmp, 0o755); err != nil {
		return "", err
	}
	os.WriteFile(filepath.Join(tmp, ".done"), nil, 0o644)
	os.RemoveAll(dir)
	if err := os.Rename(tmp, dir); err != nil {
		os.RemoveAll(tmp)
		if _, e := os.Stat(filepath.Join(dir, ".done")); e == nil {
			return dir, nil // another process wrote it
		}
		return "", err
	}
	return dir, nil
}

func perlinTextureFile(n string) bool {
	for _, e := range []string{".png", ".tga", ".jpg", ".jpeg", ".json"} {
		if strings.HasSuffix(n, e) {
			return true
		}
	}
	return false
}

// perlinPacks are the folders the helper loads for this library, highest priority first.
func (lib *uiLib) perlinPacks(fonts string) ([]string, error) {
	var out []string
	for i := len(lib.packSrc) - 1; i >= 0; i-- {
		d, err := perlinPackDir(lib.packSrc[i])
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	d, err := perlinPackDir(lib.gameSrc)
	if err != nil {
		return nil, err
	}
	out = append(out, d)
	if fonts != "" {
		out = append(out, fonts)
	}
	return out, nil
}

// perlinProcFor is the helper process with these packs loaded (a few are kept, one per pack set).
func perlinProcFor(path string, packs []string) (*perlinProc, error) {
	key := strings.Join(packs, "\x00")
	perlinState.mu.Lock()
	if perlinState.procs == nil {
		perlinState.procs = map[string]*perlinProc{}
	}
	p := perlinState.procs[key]
	if p == nil {
		if len(perlinState.procs) >= 4 {
			var old string
			var at time.Time
			for k, q := range perlinState.procs {
				if old == "" || q.used.Before(at) {
					old, at = k, q.used
				}
			}
			perlinState.procs[old].stop()
			delete(perlinState.procs, old)
		}
		p = &perlinProc{}
		perlinState.procs[key] = p
	}
	if !perlinState.idle {
		perlinState.idle = true
		go perlinIdle()
	}
	perlinState.mu.Unlock()
	p.mu.Lock()
	defer p.mu.Unlock()
	p.used = time.Now()
	if p.cmd != nil && p.key == key {
		return p, nil
	}
	if err := p.start(path); err != nil {
		return nil, err
	}
	var r struct {
		OK          bool
		Error       string
		Fonts       string
		Diagnostics []string
	}
	if err := p.call(map[string]any{"op": "load", "packs": packs}, &r); err != nil {
		p.stop()
		return nil, err
	}
	if !r.OK {
		p.stop()
		return nil, fmt.Errorf("load: %s %v", r.Error, r.Diagnostics)
	}
	p.key = key
	perlinWarn("fonts:"+r.Fonts, "fonts: "+r.Fonts)
	return p, nil
}

// perlinIdle stops the helpers no screen used for perlinIdleAfter, but the last used one (each
// holds its packs in memory); one is started again when its packs' screens are drawn again.
func perlinIdle() {
	for range time.Tick(30 * time.Second) {
		perlinState.mu.Lock()
		last := ""
		for k, p := range perlinState.procs {
			if last == "" || p.used.After(perlinState.procs[last].used) {
				last = k
			}
		}
		for k, p := range perlinState.procs {
			if k == last || time.Since(p.used) < perlinIdleAfter || !p.mu.TryLock() {
				continue
			}
			p.stop()
			p.mu.Unlock()
			delete(perlinState.procs, k)
		}
		perlinState.mu.Unlock()
	}
}

const perlinIdleAfter = 2 * time.Minute

func (p *perlinProc) start(path string) error {
	p.stop()
	cmd := exec.Command(path)
	in, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		return err
	}
	p.cmd, p.in, p.out = cmd, in, bufio.NewReaderSize(out, 1<<20)
	return nil
}

func (p *perlinProc) stop() {
	if p.cmd == nil {
		return
	}
	p.in.Close()
	if p.cmd.Process != nil {
		p.cmd.Process.Kill()
	}
	p.cmd.Wait()
	p.cmd, p.key = nil, ""
}

// call sends one request and reads its answer (the caller holds p.mu).
func (p *perlinProc) call(req any, resp any) error {
	if p.cmd == nil {
		return errors.New("not running")
	}
	b, _ := json.Marshal(req)
	if _, err := p.in.Write(append(b, '\n')); err != nil {
		return err
	}
	line, err := p.out.ReadBytes('\n')
	if err != nil {
		return err
	}
	return json.Unmarshal(line, resp)
}

// perlinControl is one control of the helper's answer.
type perlinControl struct {
	P       int            `json:"p"`
	ID      string         `json:"id"`
	Path    string         `json:"path"`
	Type    string         `json:"type"`
	Coll    string         `json:"coll"`
	Index   int            `json:"index"`
	Layer   float64        `json:"layer"`
	Rect    [4]float64     `json:"rect"`
	Clip    [4]float64     `json:"clip"`
	Alpha   float64        `json:"alpha"`
	Inside  bool           `json:"scrolled"`
	Quad    []float64      `json:"quad"`
	Enabled bool           `json:"enabled"`
	Text    string         `json:"text"`
	Lines   []string       `json:"lines"`
	Props   map[string]any `json:"props"`
	Bag     map[string]any `json:"bag"`
	Scroll  []float64      `json:"scroll"`
}

type perlinFrame struct {
	OK       bool            `json:"ok"`
	Error    string          `json:"error"`
	Ms       float64         `json:"ms"`
	Controls []perlinControl `json:"controls"`
	Draws    []int           `json:"draws"`
	Missing  []string        `json:"missing"`
}

// perlinLabel is a label's text and wrapped lines as the helper measured them.
type perlinLabel struct {
	text  string
	lines []string
}

// perlinScreen lays a form's screen out on the helper: its controls as the Go engine's controls,
// and the labels' texts. ok is false when the helper is not there or failed (the Go engine then).
func (lib *uiLib) perlinScreen(d *DrawData, sc float64, content bool) (top *jsonui.Control, labels map[*jsonui.Control]perlinLabel, ok bool) {
	if d.NPC || d.Side != nil || d.showAll {
		return nil, nil, false
	}
	path, fonts := perlinFind()
	if path == "" {
		return nil, nil, false
	}
	if lib.gameSrc == nil {
		perlinWarn("nogame", "the game's UI pack is not given: drawn screens use the Go engine")
		return nil, nil, false
	}
	packs, err := lib.perlinPacks(fonts)
	if err != nil {
		perlinWarn("packs:"+err.Error(), "writing the packs out failed, the Go engine lays out: "+err.Error())
		return nil, nil, false
	}
	// Laid out at the scale of the text Java draws (normal, small or large text), so a line the
	// layout measured with the game's font is as wide as the line Java draws; the rects are then
	// scaled to the screen's scale sc.
	k := perlinTextScale(sc)
	req := lib.perlinRequest(d, k)
	var fr perlinFrame
	for try := 0; ; try++ {
		p, err := perlinProcFor(path, packs)
		if err == nil {
			p.mu.Lock()
			err = p.call(req, &fr)
			if err != nil {
				p.stop()
			}
			p.mu.Unlock()
		}
		if err == nil {
			break
		}
		if try == 1 {
			perlinDisable(err.Error())
			return nil, nil, false
		}
		JSONUILog("delta: jsonui helper: " + err.Error() + "; starting it again")
	}
	if dir := os.Getenv("DELTA_JSONUI_DUMP"); dir != "" {
		// Each request and the helper's answer, for looking into a screen drawn wrong.
		os.MkdirAll(dir, 0o755)
		n := strconv.FormatInt(time.Now().UnixNano(), 36)
		b, _ := json.MarshalIndent(req, "", " ")
		os.WriteFile(filepath.Join(dir, n+"_req.json"), b, 0o644)
		b, _ = json.MarshalIndent(fr, "", " ")
		os.WriteFile(filepath.Join(dir, n+"_frame.json"), b, 0o644)
	}
	if !fr.OK {
		perlinWarn("layout:"+fr.Error, "layout failed, the Go engine lays this screen out: "+fr.Error)
		return nil, nil, false
	}
	cs, labels := perlinControls(fr.Controls, k/sc)
	return perlinTop(fr.Controls, cs, content), labels, true
}

// perlinTextScale is the size of the text Java draws a screen laid out at sc with, against the
// game's 8 pixel text.
func perlinTextScale(sc float64) float64 {
	switch (&uiBuild{scale: sc}).small() {
	case textSmall:
		return smallText
	case textLarge:
		return largeText
	}
	return 1
}

// Warm starts the layout helper with the atlas's packs (it prebuilds their form screens), so the
// first form drawn does not wait for it. Nothing happens without the helper.
func (a *DrawAtlas) Warm() {
	if a == nil {
		return
	}
	lib := a.uiLib()
	path, fonts := perlinFind()
	if lib == nil || path == "" || lib.gameSrc == nil {
		return
	}
	packs, err := lib.perlinPacks(fonts)
	if err != nil {
		return
	}
	t := time.Now()
	if _, err := perlinProcFor(path, packs); err != nil {
		perlinWarn("warm:"+err.Error(), "starting it failed: "+err.Error())
		return
	}
	perlinWarn("warm:"+strings.Join(packs, ","), fmt.Sprintf("packs loaded and form screens prebuilt in %s", time.Since(t).Round(time.Millisecond)))
}

// perlinRequest is the layout request for a form: the screen's globals, the form's factories and
// its collections, as the client hosts a form.
func (lib *uiLib) perlinRequest(d *DrawData, sc float64) map[string]any {
	globals := map[string]any{"#default_visibility": true, "#gamepad_helper_visible": false, "#not_data_bound": true,
		"#title_text": d.Title, "#form_text": d.Body, "#form_button_length": len(d.Buttons),
		"#submit_button_visible": true, "#close_button_visible": true, "#is_using_gamepad": false}
	factories := map[string]any{}
	collections := map[string]any{}
	radio := map[string]any{}
	formProps := map[string]any{"#title_text": d.Title, "#form_text": d.Body}
	if d.Custom == nil {
		factories["server_form_factory"] = []any{map[string]any{"id": "long_form", "properties": formProps}}
		items, rows := make([]any, len(d.Buttons)), make([]any, len(d.Buttons))
		for i, b := range d.Buttons {
			items[i] = map[string]any{"id": "button", "collection": "form_buttons", "index": i}
			rows[i] = map[string]any{"#form_button_text": b.Text, "#form_button_texture": b.Image,
				"#form_button_texture_file_system": "InUserPackage", "#is_url_button": false, "#is_url_action": false}
		}
		factories["buttons"] = items
		collections["form_buttons"] = rows
	} else {
		sub := d.Submit
		if sub == "" {
			sub = "Submit"
		}
		globals["#custom_form_length"] = len(d.Custom)
		globals["#submit_text"] = sub
		factories["server_form_factory"] = []any{map[string]any{"id": "custom_form", "properties": formProps}}
		b := &uiBuild{lib: lib, data: d, elem: -1, scale: sc}
		items, rows := make([]any, len(d.Custom)), make([]any, len(d.Custom))
		drop := -1
		for i, e := range d.Custom {
			items[i] = map[string]any{"id": e.Type, "collection": "custom_form", "index": i}
			b.elem = i
			rows[i] = strMap(b.customCollection("custom_form", &uiInst{coll: i}))
			if (e.Type == "dropdown" || e.Type == "multiselect") && (drop < 0 || d.Open == i+1) {
				drop = i
			}
		}
		factories["buttons"] = items
		collections["custom_form"] = rows
		if drop >= 0 && d.Custom[drop].Type == "dropdown" {
			radio["custom_dropdown"] = d.Custom[drop].Index
		}
		if drop >= 0 {
			// The options of the open dropdown (else the first): the list the client fills when it opens.
			b.elem = drop
			for _, name := range []string{"custom_dropdown", "custom_multiselect"} {
				var opts []any
				for k := range d.Custom[drop].Options {
					opts = append(opts, strMap(b.customCollection(name, &uiInst{coll: k})))
				}
				collections[name] = opts
			}
		}
	}
	return map[string]any{"op": "layout", "ref": "server_form.third_party_server_screen",
		"w": uiCanvasW / sc, "h": uiCanvasH / sc, "scale": 1, "globals": globals, "factories": factories, "collections": collections, "radio": radio}
}

// perlinControls makes the helper's controls the Go engine's: names, types, resolved properties,
// property bags, rects (layout units), alpha, collections. The root is the first control.
func perlinControls(pcs []perlinControl, f float64) ([]*jsonui.Control, map[*jsonui.Control]perlinLabel) {
	if len(pcs) == 0 {
		return nil, nil
	}
	cs := make([]*jsonui.Control, len(pcs))
	eff := make([]float64, len(pcs))
	labels := map[*jsonui.Control]perlinLabel{}
	for i, pc := range pcs {
		c := &jsonui.Control{ID: i, Name: pc.ID, Type: pc.Type, Props: pc.Props, Bag: pc.Bag, Visible: true, EffVisible: true,
			Layer: pc.Layer, Rect: [4]float64{pc.Rect[0] * f, pc.Rect[1] * f, pc.Rect[2] * f, pc.Rect[3] * f}, Alpha: 1}
		if !pc.Inside {
			c.Clip = &[4]float64{pc.Clip[0] * f, pc.Clip[1] * f, pc.Clip[2] * f, pc.Clip[3] * f}
		}
		if pc.Quad != nil {
			c.Quad = append([]float64{}, pc.Quad...)
			for k := 0; k < 4 && k < len(c.Quad); k++ {
				c.Quad[k] *= f
			}
		}
		if c.Props == nil {
			c.Props = map[string]any{}
		}
		if c.Bag == nil {
			c.Bag = map[string]any{}
		}
		if !pc.Enabled {
			c.Bag["#enabled"] = false
		}
		eff[i] = pc.Alpha
		if pc.P >= 0 && pc.P < i {
			par := cs[pc.P]
			c.Parent = par
			par.Children = append(par.Children, c)
			if eff[pc.P] > 0 {
				c.Alpha = pc.Alpha / eff[pc.P]
			} else {
				c.Alpha = 0
			}
			c.Layer = pc.Layer - pcs[pc.P].Layer // the helper's layers are absolute, the engine's own
			pp := pcs[pc.P]
			if pc.Coll != "" && pc.Index >= 0 && (pp.Coll != pc.Coll || pp.Index != pc.Index) {
				par.CollName = pc.Coll
			}
		} else {
			c.Alpha = pc.Alpha
		}
		if pc.Coll != "" && pc.Index >= 0 {
			c.HasItem, c.ItemIndex = true, pc.Index
		}
		if pc.Type == "label" {
			labels[c] = perlinLabel{text: pc.Text, lines: perlinColorLines(pc.Text, pc.Lines)}
		}
		cs[i] = c
	}
	return cs, labels
}

// perlinColorLines gives the wrapped lines back their § codes: the helper's lines are the text's
// characters without its formatting codes, so the codes in force carry over to each line.
func perlinColorLines(text string, lines []string) []string {
	if !strings.Contains(text, "§") || len(lines) == 0 {
		return lines
	}
	out := make([]string, 0, len(lines))
	src := []rune(text)
	i := 0
	var active []string // the codes in force: a colour then formats
	apply := func(code rune) {
		c := strings.ToLower(string(code))
		switch {
		case strings.Contains("0123456789abcdefghijmnpqstuv", c) || c == "r":
			active = active[:0]
			if c != "r" {
				active = append(active, "§"+c)
			}
		default:
			active = append(active, "§"+c)
		}
	}
	for _, ln := range lines {
		var b strings.Builder
		b.WriteString(strings.Join(active, ""))
		want := []rune(ln)
		k := 0
		for k < len(want) && i < len(src) {
			if src[i] == '§' && i+1 < len(src) {
				b.WriteRune('§')
				b.WriteRune(src[i+1])
				apply(src[i+1])
				i += 2
				continue
			}
			if src[i] == want[k] {
				b.WriteRune(src[i])
				i++
				k++
				continue
			}
			if src[i] == ' ' || src[i] == '\n' || src[i] == '\t' {
				i++ // a break the line dropped
				continue
			}
			// The helper changed a character (a replacement glyph): keep its line's character.
			b.WriteRune(want[k])
			k++
			i++
		}
		for ; k < len(want); k++ {
			b.WriteRune(want[k])
		}
		// Codes right after the line's last character still apply to the next line.
		for i+1 < len(src) && src[i] == '§' {
			apply(src[i+1])
			i += 2
		}
		for i < len(src) && (src[i] == '\n' || src[i] == ' ') {
			i++
		}
		out = append(out, b.String())
	}
	return out
}

// perlinTop is the control the form is drawn from: the form control the server_form_factory
// made, or (content: a pack's own content around it) the panel holding that factory.
func perlinTop(pcs []perlinControl, cs []*jsonui.Control, content bool) *jsonui.Control {
	for i, pc := range pcs {
		if content && pc.Type == "factory" && pc.ID == "server_form_factory" {
			return cs[i].Parent
		}
		if !content && strings.Contains(pc.Path, "factory:server_form_factory:") {
			return cs[i]
		}
	}
	if content {
		// A pack's own content without that factory (it makes its screens itself): the game's base
		// screen has the content at its root_screen_panel.
		for i, pc := range pcs {
			if pc.ID == "root_screen_panel" {
				return cs[i]
			}
		}
	}
	return nil
}
