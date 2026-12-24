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
// caller falls back to firecracker.yml.
// Exec steps are for the external/sandboxed backend; the native
// executor refuses them (host safety) — see NeedsExternal.
func Detect(dir string) *Plan {
	local := Input{Local: true}
	switch {
	// Laravel/Django repos also carry package.json for frontend
	// assets (Vite) — the backend marker must win over JS.
	case exists(dir, "artisan") && exists(dir, "composer.json"):
		return detectPHP(dir, local)
	case exists(dir, "manage.py") && (exists(dir, "requirements.txt") || exists(dir, "pyproject.toml")):
		return detectPython(dir, local)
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
	provider := "php"
	var vars map[string]string
	cmds := []Command{{Kind: "exec", Cmd: "composer install --no-dev --optimize-autoloader --no-interaction"}}
	if exists(dir, "artisan") {
		// Laravel: a fresh clone has no .env/APP_KEY, no writable
		// storage skeleton and (11+) database-backed sessions/cache.
		// Prepare them in the builder so `artisan serve` answers on
		// first boot; file/sync drivers keep the welcome page off a
		// database. APP_KEY is baked at build time — override with
		// -e APP_KEY=... for real deployments.
		provider = "laravel"
		start = "php artisan serve --host=0.0.0.0 --port=8080"
		cmds = append(cmds, Command{Kind: "exec", Cmd: "sh -c 'test -f .env || cp .env.example .env; " +
			"mkdir -p storage/framework/cache storage/framework/sessions storage/framework/views storage/logs bootstrap/cache database; " +
			"touch database/database.sqlite; php artisan key:generate --force --no-interaction; " +
			"php artisan migrate --force --graceful --no-interaction || true'"})
		vars = map[string]string{
			"SESSION_DRIVER": "file", "CACHE_STORE": "file",
			"QUEUE_CONNECTION": "sync", "APP_ENV": "production", "APP_DEBUG": "false",
		}
	} else if exists(dir, "public/index.php") {
		start = "php -S 0.0.0.0:8080 -t public"
	}
	return &Plan{Provider: provider, Steps: []Step{
		{Name: "install", Inputs: []Input{local}, Commands: cmds, Caches: []string{"composer"}},
	}, Deploy: Deploy{Inputs: []Input{{Step: "install"}}, StartCommand: start, Variables: vars}}
}

func detectPython(dir string, local Input) *Plan {
	deps := ""
	for _, f := range []string{"requirements.txt", "pyproject.toml", "Pipfile"} {
		if b, err := os.ReadFile(filepath.Join(dir, f)); err == nil {
			deps += strings.ToLower(string(b)) + "\n"
		}
	}
	has := func(name string) bool { return strings.Contains(deps, name) }
	// Find the WSGI/ASGI entry module + app variable (app.py with
	// `app = Flask(__name__)` and no __main__ block is the common
	// Flask hello-world shape — `python3 app.py` would exit at once).
	module, appVar := "", "app"
	for _, cand := range []string{"app.py", "main.py", "server.py", "wsgi.py", "asgi.py"} {
		b, err := os.ReadFile(filepath.Join(dir, cand))
		if err != nil {
			continue
		}
		if module == "" {
			module = strings.TrimSuffix(cand, ".py")
		}
		for _, v := range []string{"app", "application"} {
			if strings.Contains(string(b), v+" = Flask") || strings.Contains(string(b), v+"=Flask") ||
				strings.Contains(string(b), v+" = FastAPI") || strings.Contains(string(b), v+"=FastAPI") {
				module, appVar = strings.TrimSuffix(cand, ".py"), v
			}
		}
	}
	provider, start := "python", "python3 main.py"
	if module != "" {
		start = "python3 " + module + ".py"
	}
	switch {
	case exists(dir, "manage.py") && has("django"):
		provider = "django"
		if has("gunicorn") {
			start = "sh -c 'python3 manage.py migrate --noinput || true; exec gunicorn --bind 0.0.0.0:8080 $(basename $(ls -d */wsgi.py 2>/dev/null | head -1) .py 2>/dev/null || echo wsgi):application'"
		} else {
			start = "sh -c 'python3 manage.py migrate --noinput || true; exec python3 manage.py runserver 0.0.0.0:8080'"
		}
	case has("fastapi") || has("uvicorn"):
		provider = "fastapi"
		if module == "" {
			module = "main"
		}
		start = "uvicorn " + module + ":" + appVar + " --host 0.0.0.0 --port 8080"
	case has("flask"):
		provider = "flask"
		if module == "" {
			module = "app"
		}
		if has("gunicorn") {
			start = "gunicorn --bind 0.0.0.0:8080 " + module + ":" + appVar
		} else {
			start = "flask --app " + module + " run --host 0.0.0.0 --port 8080"
		}
	case has("gunicorn") && module != "":
		start = "gunicorn --bind 0.0.0.0:8080 " + module + ":" + appVar
	}
	cmds := []Command{}
	if exists(dir, "requirements.txt") {
		cmds = append(cmds, Command{Kind: "exec", Cmd: "pip install -r requirements.txt"})
	} else {
		cmds = append(cmds, Command{Kind: "exec", Cmd: "pip install ."})
	}
	return &Plan{Provider: provider, Steps: []Step{
		{Name: "install", Inputs: []Input{local}, Commands: cmds, Caches: []string{"pip"}},
	}, Deploy: Deploy{Inputs: []Input{{Step: "install"}}, StartCommand: start}}
}
