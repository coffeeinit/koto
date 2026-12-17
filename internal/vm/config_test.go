package vm

import (
	"testing"

	"github.com/coffeeinit/koto/internal/fc"
)

func TestNetworkRateLimiterPayloadAndCPUTemplate(t *testing.T) {
	if !fc.IsValidCPUTemplate("C3") {
		t.Fatalf("expected C3 to be a valid Firecracker CPU template")
	}
	if fc.IsValidCPUTemplate("UNKNOWN") {
		t.Fatalf("expected UNKNOWN to be invalid CPU template")
	}

	payload, err := networkRateLimiterPayload("eth0", "10M", "5M", false)
	if err != nil {
		t.Fatalf("networkRateLimiterPayload: %v", err)
	}
	if payload["iface_id"] != "eth0" {
		t.Fatalf("expected iface_id=eth0, got %v", payload["iface_id"])
	}
	if _, ok := payload["rx_rate_limiter"]; !ok {
		t.Fatalf("expected rx_rate_limiter in payload")
	}
	if _, ok := payload["tx_rate_limiter"]; !ok {
		t.Fatalf("expected tx_rate_limiter in payload")
	}

	rmPayload, err := networkRateLimiterPayload("eth0", "", "", true)
	if err != nil {
		t.Fatalf("networkRateLimiterPayload rm: %v", err)
	}
	if _, ok := rmPayload["rx_rate_limiter"]; !ok {
		t.Fatalf("expected zeroed rx_rate_limiter on rm")
	}
}
