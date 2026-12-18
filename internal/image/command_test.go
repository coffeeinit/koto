package image

import (
	"reflect"
	"testing"
)

// Regression: nginx entrypoint was prepended twice (stored merged
// command + supervisor merge), entrypoint script looped.
func TestMergeCommandEntrypointNotDoubled(t *testing.T) {
	img := &Image{}
	img.Config.Entrypoint = []string{"/docker-entrypoint.sh"}
	img.Config.Cmd = []string{"nginx", "-g", "daemon off;"}
	want := []string{"/docker-entrypoint.sh", "nginx", "-g", "daemon off;"}
	if got := MergeCommand(img, nil); !reflect.DeepEqual(got, want) {
		t.Fatalf("merge = %v want %v", got, want)
	}
	// Older records: Command already contains entrypoint.
	if got := MergeCommand(img, want); !reflect.DeepEqual(got, want) {
		t.Fatalf("merged-record = %v want %v", got, want)
	}
}
