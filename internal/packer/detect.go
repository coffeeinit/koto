package packer

import (
	"encoding/json"
	"os"
	"path/filepath"
)

func exists(dir, name string) bool { _, err := os.Stat(filepath.Join(dir, name)); return err == nil }

// Detect builds a plan for the three supported no-compile stacks:
// JS/React (package.json), PHP (composer.json), Python
// (requirements.txt/pyproject.toml). Anything else returns nil and the
// caller falls back to railpack/buildkit external or koto.yml.
// Exec steps are for the external/sandboxed backend; the native
// executor refuses them (host safety) — see NeedsExternal.
func Detect(dir string) *Plan {
	local := Input{Local: true}
	switch {
	case exists(dir, "package.json"):
		return detectJS(dir, local)
	case exists(dir, "composer.json"):
		return detectPHP(dir, local)
	case exists(dir, "requirements.txt") || exists(dir, "pyproject.toml"):
		return detectPython(dir, local)
	}
	return nil
}

func detectJS(dir string, local Input) *Plan {
	var pkg struct {
		Scripts map[string]string `json:"scripts"`
		Main    string            `json:"main"`
		Deps    map[string]string `json:"dependencies"`
		DevDeps map[string]string `json:"devDependencies"`
	}
	b, _ := os.ReadFile(filepath.Join(dir, "package.json"))
	_ = json.Unmarshal(b, &pkg)
	pm, install, run := "npm", "npm install --omit=dev", "npm run"
	switch {
	case exists(dir, "pnpm-lock.yaml"):
		pm, install, run = "pnpm", "pnpm install --prod --frozen-lockfile", "pnpm run"
	case exists(dir, "yarn.lock"):
		pm, install, run = "yarn", "yarn install --production --frozen-lockfile", "yarn"
	case exists(dir, "bun.lockb") || exists(dir, "bun.lock"):
		pm, install, run = "bun", "bun install --production", "bun run"
	case exists(dir, "package-lock.json"):
		install = "npm ci --omit=dev"
	}
	provider := "js"
	if pkg.Deps["react"] != "" || pkg.DevDeps["react"] != "" || pkg.Deps["next"] != "" {
		provider = "react"
	}
	steps := []Step{{Name: "install", Inputs: []Input{local},
		Commands: []Command{{Kind: "exec", Cmd: install}}, Caches: []string{pm}}}
	last := "install"
	if pkg.Scripts["build"] != "" {
		steps = append(steps, Step{Name: "build", Inputs: []Input{{Step: "install"}},
			Commands: []Command{{Kind: "exec", Cmd: run + " build"}}})
		last = "build"
	}
	start := pkg.Scripts["start"]
	if start == "" {
		switch {
		case pkg.Scripts["build"] != "" && (exists(dir, "vite.config.js") || exists(dir, "vite.config.ts")):
			start = "npx serve -s dist -l 8080"
		case pkg.Main != "":
			start = "node " + pkg.Main
		default:
			start = "node index.js"
		}
	}
	return &Plan{Provider: provider, Steps: steps,
		Deploy: Deploy{Inputs: []Input{{Step: last}}, StartCommand: start}}
}

func detectPHP(dir string, local Input) *Plan {
	start := "php -S 0.0.0.0:8080 -t ."
	if exists(dir, "artisan") {
		start = "php artisan serve --host=0.0.0.0 --port=8080"
	} else if exists(dir, "public/index.php") {
		start = "php -S 0.0.0.0:8080 -t public"
	}
	return &Plan{Provider: "php", Steps: []Step{
		{Name: "install", Inputs: []Input{local},
			Commands: []Command{{Kind: "exec", Cmd: "composer install --no-dev --optimize-autoloader"}},
			Caches:   []string{"composer"}},
	}, Deploy: Deploy{Inputs: []Input{{Step: "install"}}, StartCommand: start}}
}

func detectPython(dir string, local Input) *Plan {
	start := "python3 main.py"
	for _, cand := range []string{"app.py", "main.py", "server.py", "wsgi.py"} {
		if exists(dir, cand) {
			start = "python3 " + cand
			break
		}
	}
	cmds := []Command{}
	if exists(dir, "requirements.txt") {
		cmds = append(cmds, Command{Kind: "exec", Cmd: "pip install -r requirements.txt"})
	} else {
		cmds = append(cmds, Command{Kind: "exec", Cmd: "pip install ."})
	}
	return &Plan{Provider: "python", Steps: []Step{
		{Name: "install", Inputs: []Input{local}, Commands: cmds, Caches: []string{"pip"}},
	}, Deploy: Deploy{Inputs: []Input{{Step: "install"}}, StartCommand: start}}
}
