package image

import "testing"

func TestStepsFromYMLImage(t *testing.T) {
	yi := YMLImage{
		Name:     "agent-sandbox-base",
		From:     "alpine:3.20",
		Kernel:   "fc-6.1",
		Packages: []string{"busybox", "socat"},
		Copy:     []YMLCopy{{Src: "start.sh", Dst: "/start.sh"}},
		Symlinks: map[string]string{"/init": "/sbin/tini"},
		Run:      []string{"chmod +x /start.sh"},
		Labels:   map[string]string{"template.name": "base"},
	}
	steps := StepsFromYMLImage(yi)
	if len(steps) != 6 {
		t.Fatalf("expected 6 YAML steps, got %d: %+v", len(steps), steps)
	}
	if steps[0].Instruction != "FROM" || steps[1].Instruction != "RUN" || steps[2].Instruction != "COPY" || steps[3].Instruction != "SYMLINK" || steps[4].Instruction != "RUN" || steps[5].Instruction != "LABEL" {
		t.Fatalf("unexpected YAML steps order: %+v", steps)
	}
}
