package packer

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

// staticServeCmd serves ./dist (SPA fallback to index.html) on 8080
// using only node builtins — no npx download at VM runtime.
const staticServeCmd = "node -e \"const h=require('http'),f=require('fs'),p=require('path');const t={'.html':'text/html','.js':'text/javascript','.css':'text/css','.json':'application/json','.svg':'image/svg+xml','.png':'image/png','.ico':'image/x-icon'};h.createServer((q,r)=>{let u=decodeURIComponent(q.url.split('?')[0]);let fp=p.join('dist',u==='/'?'index.html':u);if(!fp.startsWith('dist')||!f.existsSync(fp)||f.statSync(fp).isDirectory())fp='dist/index.html';r.writeHead(200,{'Content-Type':t[p.extname(fp)]||'application/octet-stream'});f.createReadStream(fp).pipe(r)}).listen(8080,'0.0.0.0',()=>console.log('serving dist on 8080'))\""

func exists(dir, name string) bool { _, err := os.Stat(filepath.Join(dir, name)); return err == nil }

// Detect builds a plan for the three supported no-compile stacks:
// JS/React (package.json), PHP (composer.json), Python
// (requirements.txt/pyproject.toml). Anything else returns nil and the
// caller falls back to koto.yml.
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
	if pkg.Scripts["build"] != "" {
		// Build tools (vite, tsc, react-scripts) live in
		// devDependencies: a production-only install makes
		// `npm run build` fail with exit 127 (vite: not found).
		install = strings.ReplaceAll(install, " --omit=dev", "")
		install = strings.ReplaceAll(install, " --prod", "")
		install = strings.ReplaceAll(install, " --production", "")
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
	// Vite/React one-pagers: build output is static dist/. Serve it on
	// 8080 with a zero-dependency node server instead of the dev/preview
	// script (vite 5173 / preview 4173, not production-shaped).
	if pkg.Scripts["build"] != "" && (exists(dir, "vite.config.js") || exists(dir, "vite.config.ts") || pkg.Deps["react"] != "") &&
		(start == "" || strings.Contains(start, "vite") || strings.Contains(start, "react-scripts")) {
		start = staticServeCmd
	}
	if start == "" {
		switch {
		case pkg.Scripts["build"] != "" && (exists(dir, "vite.config.js") || exists(dir, "vite.config.ts")):
			start = staticServeCmd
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
			Commands: []Command{{Kind: "exec", Cmd: "composer install --no-dev --optimize-autoloader --no-interaction"}},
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
