package vm

import (
	"strings"
	"testing"
)

func TestPortGroupRemoved(t *testing.T) {
	for _, rest := range [][]string{nil, {"ls"}, {"publish", "web", "8080:80"}, {"rm", "8080"}} {
		if err := PortGroup(rest); err == nil || !strings.Contains(err.Error(), "no host port publishing/DNAT") {
			t.Errorf("PortGroup %v err = %v", rest, err)
		}
	}
	if err := PortForward([]string{"web", "8080:80"}); err == nil ||
		!strings.Contains(err.Error(), "allow_in") {
		t.Errorf("PortForward err = %v", err)
	}
}
