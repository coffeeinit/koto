package snapshot

import (
	"encoding/json"
	"os"

	"github.com/coffeeinit/koto/internal/util"
)

func readDirNames(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range entries {
		if e.IsDir() {
			out = append(out, e.Name())
		}
	}
	return out, nil
}

func readMeta(path string, m *Meta) error { return util.ReadJSON(path, m) }

// jsonMarshal encodes a value as JSON.
func jsonMarshal(v any) ([]byte, error) { return json.Marshal(v) }
