package util

import "testing"

func TestParseMemoryMaxAndSizeOverflow(t *testing.T) {
	if _, err := ParseMemory("2097152"); err == nil {
		t.Error("plain memory over MaxMemoryMiB accepted")
	}
	if _, err := ParseMemory("2T"); err == nil {
		t.Error("suffixed memory over MaxMemoryMiB accepted")
	}
	if mib, err := ParseMemory("1T"); err != nil || mib != MaxMemoryMiB {
		t.Errorf("ParseMemory(1T) = %d, %v; want %d", mib, err, MaxMemoryMiB)
	}
	if _, err := ParseSize("999999999999999999T"); err == nil {
		t.Error("overflowing size accepted")
	}
	if _, err := ParseSize("-5"); err == nil {
		t.Error("negative size accepted")
	}
}
