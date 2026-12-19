package network

import (
	"reflect"
	"testing"
)

func TestTapAddArgsOwner(t *testing.T) {
	jailed := tapAddArgs("kt-abc", 1000, 1000)
	wantJailed := []string{"tuntap", "add", "dev", "kt-abc", "mode", "tap", "user", "1000", "group", "1000"}
	if !reflect.DeepEqual(jailed, wantJailed) {
		t.Fatalf("jailed tapAddArgs = %v, want %v", jailed, wantJailed)
	}

	custom := tapAddArgs("kt-abc", 1234, 4321)
	wantCustom := []string{"tuntap", "add", "dev", "kt-abc", "mode", "tap", "user", "1234", "group", "4321"}
	if !reflect.DeepEqual(custom, wantCustom) {
		t.Fatalf("custom tapAddArgs = %v, want %v", custom, wantCustom)
	}

	unjailed := tapAddArgs("kt-abc", 0, 0)
	wantUnjailed := []string{"tuntap", "add", "dev", "kt-abc", "mode", "tap"}
	if !reflect.DeepEqual(unjailed, wantUnjailed) {
		t.Fatalf("unjailed tapAddArgs = %v, want %v", unjailed, wantUnjailed)
	}
}

func TestTapRecreateDecision(t *testing.T) {
	cases := []struct {
		name      string
		ownerUID  int
		exists    bool
		carrierUp bool
		want      bool
		wantErr   bool
	}{
		{"no tap yet, jailed", 1000, false, false, false, false},
		{"stale root tap, jailed", 1000, true, false, true, false},
		{"live tap, jailed", 1000, true, true, false, true},
		{"stale tap, unjailed keeps reuse", 0, true, false, false, false},
		{"live tap, unjailed keeps reuse", 0, true, true, false, false},
	}
	for _, tc := range cases {
		got, err := tapRecreateDecision(tc.ownerUID, tc.exists, tc.carrierUp)
		if got != tc.want || (err != nil) != tc.wantErr {
			t.Fatalf("%s: tapRecreateDecision(%d, %v, %v) = %v, %v; want %v, err=%v",
				tc.name, tc.ownerUID, tc.exists, tc.carrierUp, got, err, tc.want, tc.wantErr)
		}
	}
}
