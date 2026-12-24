package yamlx

import "testing"

func TestParseBlockYAMLAndHelpers(t *testing.T) {
	raw := `
koto: 1
name: sandbox-stack
env:
  MODE: prod
images:
  py-sandbox:
    from: agent-sandbox-base:latest
    packages: [python3, poetry]
    labels:
      template.name: "python"
services:
  app:
    cpus: 2
    smt: true
    depends_on:
      - db
`
	doc, err := Parse([]byte(raw))
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	if Int(doc["koto"]) != 1 || Str(doc["name"]) != "sandbox-stack" {
		t.Fatalf("unexpected root fields: %+v", doc)
	}
	imgs := Map(doc["images"])
	py := Map(imgs["py-sandbox"])
	pkgs := StrList(py["packages"])
	if len(pkgs) != 2 || pkgs[0] != "python3" || pkgs[1] != "poetry" {
		t.Fatalf("unexpected packages list: %v", pkgs)
	}
	svcs := Map(doc["services"])
	app := Map(svcs["app"])
	if !Bool(app["smt"]) || Int(app["cpus"]) != 2 {
		t.Fatalf("unexpected service vm fields: %+v", app)
	}
	deps := StrList(app["depends_on"])
	if len(deps) != 1 || deps[0] != "db" {
		t.Fatalf("unexpected depends_on: %v", deps)
	}
}

func TestParseUnclosedFlow(t *testing.T) {
	if _, err := Parse([]byte("name: [unclosed\nfrom: scratch\n")); err == nil {
		t.Fatal("unclosed flow list accepted")
	}
	if _, err := Parse([]byte("cmd: [\"/bin/sh\", \"-c\", \"echo [hi]\"]\n")); err != nil {
		t.Fatalf("quoted brackets rejected: %v", err)
	}
}
