package cli

import (
	"testing"

	"github.com/coffeeinit/koto/internal/errs"
)

func TestFlagsParseAndPlanned(t *testing.T) {
	var name, file string
	var cpus int
	var smt bool
	var labels []string

	fs := NewFlags()
	fs.Str("n,name", &name)
	fs.Str("f,file", &file)
	fs.Int("cpus", &cpus)
	fs.Bool("smt", &smt)
	fs.Slice("l,label", &labels)
	fs.Plan("gpu", "GPU passthrough planned")

	pos, err := fs.Parse([]string{"--name", "vm1", "-f=koto.yml", "--cpus=4", "--smt", "-l", "a=1", "-l", "b=2", "alpine:3.20"}, "usage")
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	if name != "vm1" || file != "koto.yml" || cpus != 4 || !smt || len(labels) != 2 || len(pos) != 1 || pos[0] != "alpine:3.20" {
		t.Fatalf("unexpected parsed flags: name=%s file=%s cpus=%d smt=%v labels=%v pos=%v", name, file, cpus, smt, labels, pos)
	}

	_, err = fs.Parse([]string{"--gpu"}, "usage")
	if errs.CodeOf(err) != errs.ExitUsage {
		t.Fatalf("expected ExitUsage for planned flag, got %v", err)
	}
}

func TestFlagsSeen(t *testing.T) {
	var boot, noAPI bool
	var logPath string
	fs := NewFlags()
	fs.Bool("boot-timer", &boot)
	fs.Bool("no-api", &noAPI)
	fs.Str("log-path", &logPath)
	if _, err := fs.Parse([]string{"web", "--boot-timer=false", "--log-path="}, "usage"); err != nil {
		t.Fatal(err)
	}
	if !fs.Seen("boot-timer") || !fs.Seen("log-path") {
		t.Fatal("explicitly given flags must be Seen even with false/empty values")
	}
	if fs.Seen("no-api") {
		t.Fatal("absent flag marked Seen")
	}
	if boot || logPath != "" {
		t.Fatalf("values: boot=%v logPath=%q", boot, logPath)
	}
}
