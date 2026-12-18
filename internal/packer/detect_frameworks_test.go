package packer

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeFiles(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, body := range files {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// Laravel skeleton shape: composer.json + artisan + package.json (Vite).
// Backend must win over JS, start via artisan serve, prepare .env/key.
func TestDetectLaravelBeatsPackageJSON(t *testing.T) {
	dir := writeFiles(t, map[string]string{
		"composer.json": `{"name":"laravel/laravel","require":{"laravel/framework":"^12.0"}}`,
		"artisan":       "#!/usr/bin/env php\n",
		"package.json":  `{"scripts":{"build":"vite build"}}`,
		".env.example":  "APP_KEY=\n",
	})
	p := Detect(dir)
	if p == nil || p.Provider != "laravel" {
		t.Fatalf("provider %+v", p)
	}
	if !strings.Contains(p.Deploy.StartCommand, "artisan serve") ||
		!strings.Contains(p.Deploy.StartCommand, "8080") {
		t.Fatalf("start %q", p.Deploy.StartCommand)
	}
	joined := ""
	for _, c := range p.Steps[0].Commands {
		joined += c.Cmd + "\n"
	}
	for _, want := range []string{"composer install", "key:generate", ".env.example", "storage/framework"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("install commands missing %q:\n%s", want, joined)
		}
	}
	if p.Deploy.Variables["SESSION_DRIVER"] != "file" {
		t.Fatalf("variables %+v", p.Deploy.Variables)
	}
}

// Flask hello-world shape (render-examples/flask-hello-world):
// app.py defines app, no __main__; gunicorn in requirements.
func TestDetectFlaskGunicornAndFlaskRun(t *testing.T) {
	app := "from flask import Flask\napp = Flask(__name__)\n@app.route('/')\ndef hello():\n    return 'Hello, World!'\n"
	dir := writeFiles(t, map[string]string{
		"app.py": app, "requirements.txt": "flask\ngunicorn\n",
	})
	p := Detect(dir)
	if p == nil || p.Provider != "flask" || p.Deploy.StartCommand != "gunicorn --bind 0.0.0.0:8080 app:app" {
		t.Fatalf("flask+gunicorn %+v", p)
	}
	dir2 := writeFiles(t, map[string]string{
		"app.py": app, "requirements.txt": "flask==3.0.0\n",
	})
	p2 := Detect(dir2)
	if p2 == nil || p2.Provider != "flask" ||
		p2.Deploy.StartCommand != "flask --app app run --host 0.0.0.0 --port 8080" {
		t.Fatalf("flask run %+v", p2)
	}
}

func TestDetectFastAPIAndDjango(t *testing.T) {
	dir := writeFiles(t, map[string]string{
		"main.py":          "from fastapi import FastAPI\napp = FastAPI()\n",
		"requirements.txt": "fastapi\nuvicorn\n",
	})
	if p := Detect(dir); p == nil || p.Provider != "fastapi" ||
		!strings.HasPrefix(p.Deploy.StartCommand, "uvicorn main:app") {
		t.Fatalf("fastapi %+v", p)
	}
	dir2 := writeFiles(t, map[string]string{
		"manage.py":        "#!/usr/bin/env python\n",
		"requirements.txt": "django\ngunicorn\n",
		"package.json":     `{"scripts":{"build":"vite build"}}`,
	})
	if p := Detect(dir2); p == nil || p.Provider != "django" ||
		!strings.Contains(p.Deploy.StartCommand, "gunicorn") {
		t.Fatalf("django %+v", p)
	}
}
