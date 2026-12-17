package javapack

import (
	"reflect"
	"strings"
)

// The ways a pack changes a control that another pack (the game's own, most often) defines,
// the way the client applies them when it loads the packs one over another:
//
//   - a definition of the same name: its keys over the old ones, the old base kept when the
//     new key names none;
//   - "modifications": edits of the old control's arrays (controls, bindings, button_mappings,
//     variables), applied in order.

// uiModify applies a control's "modifications" to old (the control as the packs under it left
// it) and puts the control's other keys over it.
func uiModify(old, over map[string]any) map[string]any {
	out := make(map[string]any, len(old)+len(over))
	for k, v := range old {
		out[k] = v
	}
	mods, _ := over["modifications"].([]any)
	for k, v := range over {
		if k != "modifications" {
			out[k] = v
		}
	}
	for _, m := range mods {
		mod, _ := m.(map[string]any)
		if mod == nil {
			continue
		}
		name, _ := mod["array_name"].(string)
		if name == "" {
			name = "controls"
		}
		arr, _ := out[name].([]any)
		out[name] = uiModifyArray(append([]any(nil), arr...), mod)
	}
	return out
}

// uiModifyArray is one modification of an array.
func uiModifyArray(arr []any, mod map[string]any) []any {
	op, _ := mod["operation"].(string)
	var value []any
	switch v := mod["value"].(type) {
	case []any:
		value = v
	case map[string]any:
		value = []any{v}
	}
	// where finds the element the modification names: by control_name (controls) or by the
	// keys of "where" (other arrays).
	find := func(sel map[string]any, cname string) int {
		for i, e := range arr {
			em, _ := e.(map[string]any)
			if em == nil {
				continue
			}
			if cname != "" {
				for k := range em {
					if k == cname || strings.HasPrefix(k, cname+"@") {
						return i
					}
				}
				continue
			}
			if sel == nil {
				continue
			}
			match := true
			for k, v := range sel {
				if !reflect.DeepEqual(em[k], v) {
					match = false
					break
				}
			}
			if match {
				return i
			}
		}
		return -1
	}
	cname, _ := mod["control_name"].(string)
	where, _ := mod["where"].(map[string]any)
	target, _ := mod["target"].(map[string]any)
	tcontrol, _ := mod["target_control"].(string)
	// The element a move or swap acts on: "where", else the control the value names.
	subject := func() int {
		if where != nil {
			return find(where, "")
		}
		for _, v := range value {
			vm, _ := v.(map[string]any)
			for k := range vm {
				n := k
				if at := strings.IndexByte(k, '@'); at >= 0 {
					n = k[:at]
				}
				if i := find(nil, n); i >= 0 {
					return i
				}
			}
		}
		if cname != "" && (op == "move_front" || op == "move_back" || op == "remove" || op == "replace") {
			return find(nil, cname)
		}
		return -1
	}
	// anchor is the element insert_/move_ after or before are placed by.
	anchor := func() int {
		if cname != "" {
			return find(nil, cname)
		}
		if tcontrol != "" {
			return find(nil, tcontrol)
		}
		if target != nil {
			return find(target, "")
		}
		return find(where, "")
	}
	insert := func(at int, vs []any) []any {
		out := make([]any, 0, len(arr)+len(vs))
		out = append(out, arr[:at]...)
		out = append(out, vs...)
		return append(out, arr[at:]...)
	}
	cut := func(i int) any {
		e := arr[i]
		arr = append(arr[:i:i], arr[i+1:]...)
		return e
	}
	switch op {
	case "insert_back":
		return append(arr, value...)
	case "insert_front":
		return insert(0, value)
	case "insert_after", "insert_before":
		i := anchor()
		if i < 0 {
			return arr
		}
		if op == "insert_after" {
			i++
		}
		return insert(i, value)
	case "remove":
		if i := subject(); i >= 0 {
			cut(i)
		}
		return arr
	case "replace":
		i := -1
		if cname != "" {
			i = find(nil, cname)
		} else if where != nil {
			i = find(where, "")
		}
		if i < 0 {
			return arr
		}
		cut(i)
		return insert(i, value)
	case "move_front", "move_back":
		i := subject()
		if i < 0 {
			return arr
		}
		e := cut(i)
		if op == "move_front" {
			return insert(0, []any{e})
		}
		return append(arr, e)
	case "move_after", "move_before":
		var i int
		if where != nil {
			i = find(where, "")
		} else {
			i = subject()
		}
		if i < 0 {
			return arr
		}
		e := cut(i)
		j := -1
		if where != nil {
			if target != nil {
				j = find(target, "")
			}
		} else {
			j = anchor()
		}
		if j < 0 {
			return insert(min(i, len(arr)), []any{e})
		}
		if op == "move_after" {
			j++
		}
		return insert(j, []any{e})
	case "swap":
		i := find(where, "")
		if where == nil {
			i = find(nil, cname)
		}
		j := -1
		if target != nil {
			j = find(target, "")
		} else if tcontrol != "" {
			j = find(nil, tcontrol)
		}
		if i >= 0 && j >= 0 {
			arr[i], arr[j] = arr[j], arr[i]
		}
		return arr
	}
	return arr
}

// uiGameServerForm is the part of the game's own server_form.json the packs hook: the screen,
// its content and the factory that makes the form's control by its type. The form controls
// themselves (long_form, custom_form) are the game's: a screen that shows one is drawn
// without it when the pack draws over it, else it is a plain dialog.
var uiGameServerForm = map[string]map[string]any{
	"third_party_server_screen": {"$screen_content": "server_form.main_screen_content"},
	"main_screen_content": {"type": "panel", "size": []any{0.0, 0.0}, "controls": []any{
		map[string]any{"server_form_factory": map[string]any{"type": "factory", "control_ids": map[string]any{
			"long_form": "@server_form.long_form", "custom_form": "@server_form.custom_form"}}},
	}},
}
