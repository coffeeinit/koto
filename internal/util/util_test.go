package util

import (
	"os"
	"path/filepath"
	"testing"
)

func TestParseMemoryAndSize(t *testing.T) {
	mib, err := ParseMemory("1G")
	if err != nil || mib != 1024 {
		t.Fatalf("ParseMemory 1G = %d, err=%v", mib, err)
	}
	mib, err = ParseMemory("512MiB")
	if err != nil || mib != 512 {
		t.Fatalf("ParseMemory 512MiB = %d, err=%v", mib, err)
	}
	bytes, err := ParseSize("2G")
	if err != nil || bytes != 2*1024*1024*1024 {
		t.Fatalf("ParseSize 2G = %d, err=%v", bytes, err)
	}
	if _, err := ParseMemory("0M"); err == nil {
		t.Fatalf("expected zero memory error")
	}
}

func TestValidNameAndJSONRoundtrip(t *testing.T) {
	if err := ValidName("vm", "py-sandbox-1"); err != nil {
		t.Fatalf("unexpected ValidName failure: %v", err)
	}
	if err := ValidName("vm", "Bad_Name"); err == nil {
		t.Fatalf("expected invalid uppercase/underscore error")
	}
	dir := t.TempDir()
	p := filepath.Join(dir, "sample.json")
	in := map[string]string{"hello": "world"}
	if err := WriteJSON(p, in); err != nil {
		t.Fatalf("WriteJSON: %v", err)
	}
	var out map[string]string
	if err := ReadJSON(p, &out); err != nil {
		t.Fatalf("ReadJSON: %v", err)
	}
	if out["hello"] != "world" {
		t.Fatalf("roundtrip mismatch: %+v", out)
	}
	digest, err := SHA256File(p)
	if err != nil || len(digest) < 16 {
		t.Fatalf("SHA256File failed: %q err=%v", digest, err)
	}
	if _, err := os.Stat(p); err != nil {
		t.Fatalf("expected file on disk: %v", err)
	}
}
