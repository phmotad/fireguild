// Package contract checks that a change keeps FireGuild's public
// contract (docs/versioning.md): what callers send still works, and what
// they read is still there.
package contract

import (
	"fmt"
	"slices"
	"sort"
)

// Breaks lists what makes schema next incompatible with schema prev. A
// request schema (in true) may grow optional fields and accept more; a
// response schema may grow fields and promise more. Neither may lose what
// callers rely on.
func Breaks(path string, prev, next map[string]any, in bool) []string {
	var out []string
	add := func(format string, a ...any) { out = append(out, path+": "+fmt.Sprintf(format, a...)) }
	if prev == nil {
		return nil
	}
	if next == nil {
		add("was removed")
		return out
	}
	if pt, nt := prev["type"], next["type"]; pt != nil && fmt.Sprint(pt) != fmt.Sprint(nt) {
		add("type changed from %v to %v", pt, nt)
	}
	pr, nr := values(prev["required"]), values(next["required"])
	if in {
		for _, r := range nr {
			if !slices.Contains(pr, r) {
				add("new required field %q (callers do not send it)", r)
			}
		}
	} else {
		for _, r := range pr {
			if !slices.Contains(nr, r) {
				add("field %q is no longer always returned", r)
			}
		}
	}
	pe, ne := prev["enum"], next["enum"]
	if pe != nil {
		pv, nv := values(pe), values(ne)
		if in {
			for _, v := range pv {
				if ne != nil && !slices.Contains(nv, v) {
					add("value %s is no longer accepted", v)
				}
			}
		} else {
			for _, v := range nv {
				if !slices.Contains(pv, v) {
					add("new value %s may be returned", v)
				}
			}
		}
	}
	pp, _ := prev["properties"].(map[string]any)
	np, _ := next["properties"].(map[string]any)
	names := make([]string, 0, len(pp))
	for k := range pp {
		names = append(names, k)
	}
	sort.Strings(names)
	for _, k := range names {
		if _, ok := np[k]; !ok {
			add("field %q was removed", k)
			continue
		}
		// A schema may be a boolean (true: anything): only maps have more to check.
		ps, _ := pp[k].(map[string]any)
		ns, _ := np[k].(map[string]any)
		if ps != nil && ns == nil {
			ns = map[string]any{}
		}
		out = append(out, Breaks(path+"."+k, ps, ns, in)...)
	}
	if pi, ok := prev["items"].(map[string]any); ok {
		ni, _ := next["items"].(map[string]any)
		out = append(out, Breaks(path+"[]", pi, ni, in)...)
	}
	return out
}

func values(v any) []string {
	l, _ := v.([]any)
	out := make([]string, 0, len(l))
	for _, x := range l {
		if s, ok := x.(string); ok {
			out = append(out, s)
		} else {
			out = append(out, fmt.Sprint(x))
		}
	}
	return out
}

// Missing lists the names in prev that next lacks: commands, settings,
// routes or events that went away.
func Missing(prev, next []string) []string {
	var out []string
	for _, p := range prev {
		if !slices.Contains(next, p) {
			out = append(out, p)
		}
	}
	return out
}
