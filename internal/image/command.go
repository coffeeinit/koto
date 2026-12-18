package image

import "strings"

// MergeCommand joins the image entrypoint and the command. A non-empty override replaces the image CMD.
func MergeCommand(img *Image, override []string) []string {
	cmd := img.Config.Cmd
	if len(override) > 0 {
		cmd = override
	}
	// Older VM records stored entrypoint+cmd already merged in Command;
	// do not prepend entrypoint twice (nginx entrypoint loop).
	if len(img.Config.Entrypoint) > 0 && len(cmd) >= len(img.Config.Entrypoint) {
		same := true
		for i, e := range img.Config.Entrypoint {
			if cmd[i] != e {
				same = false
			}
		}
		if same {
			return append([]string(nil), cmd...)
		}
	}
	var out []string
	out = append(out, img.Config.Entrypoint...)
	out = append(out, cmd...)
	return out
}

// MergeEnv merges environment lists. Later values win, and the first position of each key is kept.
func MergeEnv(imageEnv, extra []string) []string {
	m := map[string]string{}
	var order []string
	for _, kv := range append(append([]string{}, imageEnv...), extra...) {
		k, _, ok := strings.Cut(kv, "=")
		if !ok {
			continue
		}
		if _, seen := m[k]; !seen {
			order = append(order, k)
		}
		m[k] = kv
	}
	var out []string
	for _, k := range order {
		out = append(out, m[k])
	}
	return out
}
