// Package jsonui evaluates Bedrock JSON UI the way the game does: it loads the packs' ui files,
// builds a screen's control tree with its variables, bindings, factories, collections and grids,
// runs the client's frame loop until the screen settles and lays every control out. What it
// produces is a tree of controls with their properties, property bags, visibility and rectangles
// in UI units; drawing is left to the caller.
package jsonui

import (
	"bytes"
	"encoding/json"
	"sort"
	"strings"
)

// Pack is one resource pack's files. Paths are relative to the pack's root.
type Pack interface {
	File(name string) ([]byte, bool)
}

const globalVarsFile = "ui/_global_variables.json"

// SplitKey splits "name@base" into its name and base ("" when there is none).
func SplitKey(key string) (name, base string, ok bool) {
	if i := strings.IndexByte(key, '@'); i >= 0 {
		return key[:i], key[i+1:], true
	}
	return key, "", false
}

type nsEntry struct {
	base  string
	props map[string]any
}

// Defs is the control definitions of a pack stack (bottom first).
type Defs struct {
	Files      map[string]*ordered
	NS         map[string]map[string]nsEntry
	GlobalVars map[string]any
	LoadErrors []string
	flat       map[string]map[string]any
	flatDone   map[string]bool
	// Fallback gives the properties of a base no pack defines (nil: none).
	Fallback func(ref string) map[string]any
	// FromPack records which pack index (in the stack) last defined each "ns.name".
	FromPack map[string]int
}

// ordered is a JSON object with its keys in file order.
type ordered struct {
	keys []string
	vals map[string]any
}

func (o *ordered) get(k string) (any, bool) { v, ok := o.vals[k]; return v, ok }

// StripJSON removes a BOM, comments and trailing commas, as the game's reader accepts them.
func StripJSON(b []byte) []byte {
	b = bytes.TrimPrefix(b, []byte("\xef\xbb\xbf"))
	out := make([]byte, 0, len(b))
	for i := 0; i < len(b); i++ {
		c := b[i]
		switch {
		case c == '"':
			j := i + 1
			for j < len(b) && b[j] != '"' {
				if b[j] == '\\' {
					j++
				}
				j++
			}
			if j >= len(b) {
				j = len(b) - 1
			}
			out = append(out, b[i:j+1]...)
			i = j
		case c == '/' && i+1 < len(b) && b[i+1] == '/':
			for i < len(b) && b[i] != '\n' {
				i++
			}
			i--
		case c == '/' && i+1 < len(b) && b[i+1] == '*':
			k := bytes.Index(b[i+2:], []byte("*/"))
			if k < 0 {
				i = len(b)
			} else {
				i += 2 + k + 1
			}
		case c == '}' || c == ']':
			k := len(out) - 1
			for k >= 0 && (out[k] == ' ' || out[k] == '\t' || out[k] == '\n' || out[k] == '\r') {
				k--
			}
			if k >= 0 && out[k] == ',' {
				out = append(out[:k], out[k+1:]...)
			}
			out = append(out, c)
		default:
			out = append(out, c)
		}
	}
	return out
}

// decodeOrdered reads a top-level object keeping its key order (values are plain JSON).
func decodeOrdered(b []byte) (*ordered, error) {
	dec := json.NewDecoder(bytes.NewReader(StripJSON(b)))
	t, err := dec.Token()
	if err != nil {
		return nil, err
	}
	if d, ok := t.(json.Delim); !ok || d != '{' {
		return nil, errNotObject
	}
	o := &ordered{vals: map[string]any{}}
	for dec.More() {
		t, err := dec.Token()
		if err != nil {
			return nil, err
		}
		k, _ := t.(string)
		var v any
		if err := dec.Decode(&v); err != nil {
			return nil, err
		}
		if _, seen := o.vals[k]; !seen {
			o.keys = append(o.keys, k)
		}
		o.vals[k] = v
	}
	return o, nil
}

type jsonErr string

func (e jsonErr) Error() string { return string(e) }

const errNotObject = jsonErr("not an object")

// LoadDefs reads the ui files of packs (bottom first): every pack's ui/_ui_defs.json adds files;
// a file several packs have is merged element by element, a higher pack's element replacing the
// lower one's keys (one level). extraFiles are read as well even when no _ui_defs.json names them
// (nil: none).
func LoadDefs(packs []Pack, extraFiles ...string) *Defs {
	d := &Defs{Files: map[string]*ordered{}, NS: map[string]map[string]nsEntry{}, GlobalVars: map[string]any{},
		flat: map[string]map[string]any{}, flatDone: map[string]bool{}, FromPack: map[string]int{}}
	var files []string
	seen := map[string]bool{}
	add := func(rel string) {
		if !seen[strings.ToLower(rel)] {
			seen[strings.ToLower(rel)] = true
			files = append(files, rel)
		}
	}
	for _, p := range packs {
		b, ok := p.File("ui/_ui_defs.json")
		if !ok {
			continue
		}
		var defs struct {
			UIDefs []string `json:"ui_defs"`
		}
		if err := json.Unmarshal(StripJSON(b), &defs); err != nil {
			d.LoadErrors = append(d.LoadErrors, "_ui_defs.json: "+err.Error())
			continue
		}
		for _, rel := range defs.UIDefs {
			add(rel)
		}
	}
	for _, rel := range extraFiles {
		add(rel)
	}
	add(globalVarsFile)
	for _, rel := range files {
		var merged *ordered
		lastPack := map[string]int{}
		for pi, p := range packs {
			b, ok := p.File(rel)
			if !ok {
				continue
			}
			o, err := decodeOrdered(b)
			if err != nil {
				d.LoadErrors = append(d.LoadErrors, rel+": "+err.Error())
				continue
			}
			for _, k := range o.keys {
				n, _, _ := SplitKey(k)
				lastPack[n] = pi
			}
			if merged == nil {
				merged = o
				continue
			}
			for _, k := range o.keys {
				v := o.vals[k]
				name, _, hasBase := SplitKey(k)
				old := ""
				found := false
				for _, ok := range merged.keys {
					if n, _, _ := SplitKey(ok); n == name {
						old, found = ok, true
						break
					}
				}
				vm, vIsMap := v.(map[string]any)
				om, oIsMap := merged.vals[old].(map[string]any)
				if found && vIsMap && oIsMap {
					nv := make(map[string]any, len(om)+len(vm))
					for kk, vv := range om {
						nv[kk] = vv
					}
					for kk, vv := range vm {
						nv[kk] = vv
					}
					newKey := old
					if hasBase {
						newKey = k
					}
					for i, kk := range merged.keys {
						if kk == old {
							merged.keys[i] = newKey
						}
					}
					delete(merged.vals, old)
					merged.vals[newKey] = nv
				} else {
					if found {
						for i, kk := range merged.keys {
							if kk == old {
								merged.keys = append(merged.keys[:i], merged.keys[i+1:]...)
								break
							}
						}
						delete(merged.vals, old)
					}
					merged.keys = append(merged.keys, k)
					merged.vals[k] = v
				}
			}
		}
		if merged == nil {
			continue
		}
		if rel == globalVarsFile {
			for _, k := range merged.keys {
				if strings.HasPrefix(k, "$") {
					d.GlobalVars[k] = merged.vals[k]
				}
			}
			continue
		}
		d.Files[rel] = merged
		ns, _ := merged.vals["namespace"].(string)
		if ns == "" {
			continue
		}
		tab := d.NS[ns]
		if tab == nil {
			tab = map[string]nsEntry{}
			d.NS[ns] = tab
		}
		for _, k := range merged.keys {
			v, ok := merged.vals[k].(map[string]any)
			if k == "namespace" || !ok {
				continue
			}
			name, base, _ := SplitKey(k)
			if base != "" && !strings.Contains(base, ".") && !strings.HasPrefix(base, "$") {
				base = ns + "." + base
			}
			tab[name] = nsEntry{base, qualify(v, ns)}
			d.FromPack[ns+"."+name] = lastPack[name]
		}
	}
	d.applyPathOverrides()
	return d
}

// applyPathOverrides applies elements named with a path ("hud_title_text/title_frame": {...})
// to the control they name inside the element: its properties replace that control's, as a
// pack changes one control of the game's screen without copying the screen.
func (d *Defs) applyPathOverrides() {
	for ns, tab := range d.NS {
		var paths []string
		for name := range tab {
			if strings.Contains(name, "/") {
				paths = append(paths, name)
			}
		}
		sort.Slice(paths, func(i, j int) bool {
			ci, cj := strings.Count(paths[i], "/"), strings.Count(paths[j], "/")
			return ci < cj || ci == cj && paths[i] < paths[j]
		})
		for _, name := range paths {
			parts := strings.Split(name, "/")
			root, ok := tab[parts[0]]
			if !ok {
				continue
			}
			np, ok := setPath(root.props, parts[1:], tab[name].props)
			if !ok {
				continue
			}
			root.props = np
			tab[parts[0]] = root
			if d.FromPack[ns+"."+name] > d.FromPack[ns+"."+parts[0]] {
				d.FromPack[ns+"."+parts[0]] = d.FromPack[ns+"."+name]
			}
		}
	}
}

// setPath is props with the control at path (names of nested controls) given over's properties.
func setPath(props map[string]any, path []string, over map[string]any) (map[string]any, bool) {
	ctrls, _ := props["controls"].([]any)
	for i, e := range ctrls {
		em, _ := e.(map[string]any)
		if len(em) != 1 {
			continue
		}
		for k, v := range em {
			if n, _, _ := SplitKey(k); n != path[0] {
				continue
			}
			cv, _ := v.(map[string]any)
			if cv == nil {
				cv = map[string]any{}
			}
			var nv map[string]any
			if len(path) == 1 {
				nv = applyProps(cv, over)
			} else {
				var ok bool
				if nv, ok = setPath(cv, path[1:], over); !ok {
					return nil, false
				}
			}
			nc := append([]any{}, ctrls...)
			nc[i] = map[string]any{k: nv}
			out := make(map[string]any, len(props))
			for kk, vv := range props {
				out[kk] = vv
			}
			out["controls"] = nc
			return out, true
		}
	}
	return nil, false
}

// Has reports whether ref ("ns.name") is defined.
func (d *Defs) Has(ref string) bool {
	ns, name, _ := strings.Cut(ref, ".")
	_, ok := d.NS[ns][strings.Split(name, "/")[0]]
	return ok
}

// Namespaces lists the namespaces, sorted.
func (d *Defs) Namespaces() []string {
	out := make([]string, 0, len(d.NS))
	for k := range d.NS {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// Names lists a namespace's element names, sorted.
func (d *Defs) Names(ns string) []string {
	out := make([]string, 0, len(d.NS[ns]))
	for k := range d.NS[ns] {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// Raw is an element's own properties (no base applied) and its base.
func (d *Defs) Raw(ref string) (map[string]any, string, bool) {
	ns, name, _ := strings.Cut(ref, ".")
	e, ok := d.NS[ns][name]
	return e.props, e.base, ok
}

// Flat is the flattened properties of a named element, ref = "ns.name" (also "ns.name/child");
// nil when it is unknown.
func (d *Defs) Flat(ref string) map[string]any { return d.flatIn(ref, nil) }

func (d *Defs) flatIn(ref string, stack []string) map[string]any {
	if d.flatDone[ref] {
		return d.flat[ref]
	}
	ns, name, _ := strings.Cut(ref, ".")
	path := strings.Split(name, "/")
	ent, ok := d.NS[ns][path[0]]
	inStack := false
	for _, s := range stack {
		if s == ref {
			inStack = true
		}
	}
	if !ok || inStack {
		d.flat[ref], d.flatDone[ref] = nil, true
		return nil
	}
	st := append(append([]string{}, stack...), ref)
	if len(path) > 1 {
		cur := d.flatIn(ns+"."+path[0], st)
		for _, part := range path[1:] {
			var next map[string]any
			ctrls, _ := cur["controls"].([]any)
			for _, c := range ctrls {
				cm, _ := c.(map[string]any)
				for _, k := range sortedKeys(cm) {
					if n, _, _ := SplitKey(k); n == part {
						pv, _ := cm[k].(map[string]any)
						next = d.instanceIn(k, pv, ns, st)
					}
				}
			}
			cur = next
		}
		d.flat[ref], d.flatDone[ref] = cur, true
		return cur
	}
	out := map[string]any{}
	if ent.base != "" {
		b := d.flatIn(ent.base, st)
		if b == nil {
			d.LoadErrors = append(d.LoadErrors, "unknown base "+ent.base+" for "+ref)
		} else {
			for k, v := range b {
				out[k] = v
			}
		}
	}
	out = applyProps(out, ent.props)
	d.flat[ref], d.flatDone[ref] = out, true
	return out
}

// Instance is a child entry {key: props} inside controls (or a factory's control), flattened.
func (d *Defs) Instance(key string, props map[string]any, ns string) map[string]any {
	return d.instanceIn(key, props, ns, nil)
}

func (d *Defs) instanceIn(key string, props map[string]any, ns string, stack []string) map[string]any {
	name, base, _ := SplitKey(key)
	_ = name
	out := map[string]any{}
	if base != "" {
		bare := !strings.Contains(base, ".")
		if bare {
			base = ns + "." + base
		}
		b := d.flatIn(base, stack)
		if b == nil && bare {
			// A bare name that came in through a variable is not in the using file: the
			// namespace that has it.
			_, short, _ := strings.Cut(base, ".")
			for _, other := range d.Namespaces() {
				if _, ok := d.NS[other][strings.Split(short, "/")[0]]; ok {
					if b = d.flatIn(other+"."+short, stack); b != nil {
						break
					}
				}
			}
		}
		if b == nil && d.Fallback != nil {
			b = d.Fallback(base)
		}
		if b == nil {
			d.LoadErrors = append(d.LoadErrors, "unknown base "+base+" for child "+name)
		} else {
			for k, v := range b {
				out[k] = v
			}
		}
	}
	if props == nil {
		props = map[string]any{}
	}
	return applyProps(out, props)
}

func sortedKeys(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// qualify gives the bases of nested controls (and factory control ids and names) that name no
// namespace the element's own, once at load, so they resolve wherever it is inherited.
func qualify(props map[string]any, ns string) map[string]any {
	out := make(map[string]any, len(props))
	for k, v := range props {
		out[k] = v
	}
	if ctr, ok := props["controls"].([]any); ok {
		nc := make([]any, 0, len(ctr))
		for _, ent := range ctr {
			em, ok := ent.(map[string]any)
			if !ok {
				nc = append(nc, ent)
				continue
			}
			e2 := map[string]any{}
			for k, v := range em {
				name, base, has := SplitKey(k)
				if has && base != "" && !strings.Contains(base, ".") && !strings.HasPrefix(base, "$") {
					k = name + "@" + ns + "." + base
				}
				if vm, ok := v.(map[string]any); ok {
					e2[k] = qualify(vm, ns)
				} else {
					e2[k] = v
				}
			}
			nc = append(nc, e2)
		}
		out["controls"] = nc
	}
	if f, ok := props["factory"].(map[string]any); ok {
		f2 := map[string]any{}
		for k, v := range f {
			f2[k] = v
		}
		if ids, ok := f["control_ids"].(map[string]any); ok {
			f2["control_ids"] = qualifyIDs(ids, ns)
		}
		if s, ok := f["control_name"].(string); ok {
			f2["control_name"] = qualifyRef(s, ns)
		}
		out["factory"] = f2
	}
	if ids, ok := props["control_ids"].(map[string]any); ok {
		out["control_ids"] = qualifyIDs(ids, ns)
	}
	return out
}

func qualifyIDs(ids map[string]any, ns string) map[string]any {
	o := make(map[string]any, len(ids))
	for k, v := range ids {
		if s, ok := v.(string); ok {
			o[k] = qualifyRef(s, ns)
		} else {
			o[k] = v
		}
	}
	return o
}

func qualifyRef(ref, ns string) string {
	if strings.HasPrefix(ref, "@") && !strings.Contains(ref, ".") {
		return "@" + ns + "." + ref[1:]
	}
	return ref
}

func applyProps(base, props map[string]any) map[string]any {
	out := make(map[string]any, len(base)+len(props))
	for k, v := range base {
		out[k] = v
	}
	var mods []any
	for k, v := range props {
		if k == "modifications" {
			mods, _ = v.([]any)
			continue
		}
		out[k] = v
	}
	for _, m := range mods {
		if mm, ok := m.(map[string]any); ok {
			modify(out, mm)
		}
	}
	return out
}

func entryName(e any) (string, bool) {
	m, ok := e.(map[string]any)
	if !ok || len(m) != 1 {
		return "", false
	}
	for k := range m {
		n, _, _ := SplitKey(k)
		return n, true
	}
	return "", false
}

func matchEntry(e any, m map[string]any) bool {
	if cn, ok := m["control_name"]; ok {
		n, ok2 := entryName(e)
		s, _ := cn.(string)
		return ok2 && n == s
	}
	w, ok := m["where"].(map[string]any)
	em, ok2 := e.(map[string]any)
	if ok && ok2 {
		for k, v := range w {
			if !jsonEqual(em[k], v) {
				return false
			}
		}
		return true
	}
	return false
}

func modify(out map[string]any, m map[string]any) {
	arrName, _ := m["array_name"].(string)
	if arrName == "" {
		arrName = "controls"
	}
	old, _ := out[arrName].([]any)
	arr := append([]any{}, old...)
	op, _ := m["operation"].(string)
	val, hasVal := m["value"]
	var vals []any
	if l, ok := val.([]any); ok {
		vals = l
	} else if hasVal && val != nil {
		vals = []any{val}
	}
	idx := -1
	for i, e := range arr {
		if matchEntry(e, m) {
			idx = i
			break
		}
	}
	insert := func(at int, v []any) {
		n := append([]any{}, arr[:at]...)
		n = append(n, v...)
		arr = append(n, arr[at:]...)
	}
	switch {
	case op == "insert_back":
		arr = append(arr, vals...)
	case op == "insert_front":
		insert(0, vals)
	case (op == "insert_after" || op == "insert_before") && idx >= 0:
		at := idx
		if op == "insert_after" {
			at++
		}
		insert(at, vals)
	case op == "remove" && idx >= 0:
		arr = append(arr[:idx], arr[idx+1:]...)
	case op == "replace" && idx >= 0:
		rest := append([]any{}, arr[idx+1:]...)
		arr = append(append(arr[:idx], vals...), rest...)
	case (op == "move_back" || op == "move_front") && idx >= 0:
		e := arr[idx]
		arr = append(arr[:idx], arr[idx+1:]...)
		if op == "move_back" {
			arr = append(arr, e)
		} else {
			arr = append([]any{e}, arr...)
		}
	case (op == "move_after" || op == "move_before" || op == "swap") && idx >= 0:
		tgt, _ := m["target_control"].(string)
		if tgt == "" {
			tgt, _ = m["target"].(string)
		}
		j := -1
		for i, e := range arr {
			if n, ok := entryName(e); ok && n == tgt {
				j = i
				break
			}
		}
		if j >= 0 {
			if op == "swap" {
				arr[idx], arr[j] = arr[j], arr[idx]
			} else {
				e := arr[idx]
				arr = append(arr[:idx], arr[idx+1:]...)
				for i, x := range arr {
					if n, ok := entryName(x); ok && n == tgt {
						j = i
						break
					}
				}
				if op == "move_after" {
					j++
				}
				insert(j, []any{e})
			}
		}
	}
	out[arrName] = arr
}
