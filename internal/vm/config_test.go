package vm

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/coffeeinit/koto/internal/cli"
	"github.com/coffeeinit/koto/internal/fc"
)

func TestNetworkRateLimiterPayloadAndCPUTemplate(t *testing.T) {
	if !fc.IsValidCPUTemplate("C3") {
		t.Fatalf("expected C3 to be a valid Firecracker CPU template")
	}
	if fc.IsValidCPUTemplate("UNKNOWN") {
		t.Fatalf("expected UNKNOWN to be invalid CPU template")
	}

	// --rx-bw/--tx-bw keep their spec meaning: bytes per second, i.e. a
	// bandwidth bucket refilling every 1000ms.
	fs := cli.NewFlags()
	rlFlags := registerNetRateLimitFlags(fs)
	if _, err := fs.Parse([]string{"--rx-bw", "10M", "--tx-bw", "5M"}, usageNetRateLimitSet); err != nil {
		t.Fatalf("parse: %v", err)
	}
	rx, tx, err := rlFlags.build()
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	patch := fc.NetworkInterfacePatch{IfaceID: "eth0", RxRateLimiter: rx, TxRateLimiter: tx}
	data, err := json.Marshal(patch)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`"iface_id":"eth0"`,
		`"rx_rate_limiter":{"bandwidth":{"size":10485760,"refill_time":1000}}`,
		`"tx_rate_limiter":{"bandwidth":{"size":5242880,"refill_time":1000}}`,
	} {
		if !strings.Contains(string(data), want) {
			t.Fatalf("payload %s missing %s", data, want)
		}
	}

	// One direction only: the other must be absent from the PATCH body so
	// Firecracker leaves it unchanged (spec §9).
	fs = cli.NewFlags()
	rlFlags = registerNetRateLimitFlags(fs)
	if _, err := fs.Parse([]string{"--tx-bw=1M"}, usageNetRateLimitSet); err != nil {
		t.Fatalf("parse tx only: %v", err)
	}
	rx, tx, err = rlFlags.build()
	if err != nil || rx != nil || tx == nil {
		t.Fatalf("tx-only build: rx=%v tx=%v err=%v", rx, tx, err)
	}
	data, _ = json.Marshal(fc.NetworkInterfacePatch{IfaceID: "eth0", RxRateLimiter: rx, TxRateLimiter: tx})
	if strings.Contains(string(data), "rx_rate_limiter") {
		t.Fatalf("tx-only payload must not mention rx: %s", data)
	}
}
