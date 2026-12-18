package packer

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

func exists(dir, name string) bool { _, err := os.Stat(filepath.Join(dir, name)); return err == nil }

// Detect builds a plan for common stacks (minimal providers). Returns nil
// if nothing recognizable. Exec steps are for external backend; native
// executor refuses them (host safety) — see NeedsExternal.
func Detect(dir string) *Plan {
	local := Input{Local: true}
	switch {
	case exists(dir, "go.mod"):
		return &Plan{Provider: "go", Steps: []Step{
			{Name: "build", Inputs: []Input{local}, Commands: []Command{
				{Kind: "exec", Cmd: "go build -o /app/app ."},
			}, Caches: []string{"go-build"}},
		}, Deploy: Deploy{Inputs: []Input{{Step: "build", Include: []string{"/app"}}}, StartCommand: "/app/app"}}
	case exists(dir, "Cargo.toml"):
		return &Plan{Provider: "rust", Steps: []Step{
			{Name: "build", Inputs: []Input{local}, Commands: []Command{
				{Kind: "exec", Cmd: "cargo build --release"},
			}, Caches: []string{"cargo"}},
		}, Deploy: Deploy{Inputs: []Input{{Step: "build"}}, StartCommand: "./target/release/app"}}
	case exists(dir, "package.json"):
		var pkg struct {
			Scripts map[string]string `json:"scripts"`
			Main    string            `json:"main"`
		}
		b, _ := os.ReadFile(filepath.Join(dir, "package.json"))
		_ = json.Unmarshal(b, &pkg)
		steps := []Step{{Name: "install", Inputs: []Input{local}, Commands: []Command{{Kind: "exec", Cmd: "npm install --omit=dev"}}, Caches: []string{"npm"}}}
		last := "install"
		if pkg.Scripts["build"] != "" {
			steps = append(steps, Step{Name: "build", Inputs: []Input{{Step: "install"}}, Commands: []Command{{Kind: "exec", Cmd: "npm run build"}}})
			last = "build"
		}
		start := pkg.Scripts["start"]
		if start == "" {
			main := pkg.Main
			if main == "" {
				main = "index.js"
			}
			start = "node " + main
		}
		return &Plan{Provider: "node", Steps: steps, Deploy: Deploy{Inputs: []Input{{Step: last}}, StartCommand: start}}
	case exists(dir, "requirements.txt") || exists(dir, "pyproject.toml"):
		start := "python3 main.py"
		for _, cand := range []string{"app.py", "main.py", "server.py"} {
			if exists(dir, cand) {
				start = "python3 " + cand
				break
			}
		}
		cmds := []Command{}
		if exists(dir, "requirements.txt") {
			cmds = append(cmds, Command{Kind: "exec", Cmd: "pip install -r requirements.txt"})
		}
		return &Plan{Provider: "python", Steps: []Step{
			{Name: "install", Inputs: []Input{local}, Commands: cmds, Caches: []string{"pip"}},
		}, Deploy: Deploy{Inputs: []Input{{Step: "install"}}, StartCommand: start}}
	case exists(dir, "index.html"):
		// Static: native-safe (copy only), no exec.
		return &Plan{Provider: "static", Steps: []Step{
			{Name: "site", Inputs: []Input{{Local: true}}, Commands: []Command{
				{Kind: "file", Path: "/usr/local/bin/serve", Body: "#!/bin/sh\nexec python3 -m http.server 8080 --directory /srv/www\n", Mode: 0o755},
			}},
		}, Deploy: Deploy{Inputs: []Input{{Step: "site"}}, StartCommand: "/usr/local/bin/serve"}}
	}
	_ = strings.TrimSpace
	return nil
}
