package network

import "testing"

func TestParsePortStrict(t *testing.T) {
	valid := map[string]PortMap{
		"8080:80":           {Host: 8080, Guest: 80, Proto: "tcp"},
		"8080:80/udp":       {Host: 8080, Guest: 80, Proto: "udp"},
		"8080:80/UDP":       {Host: 8080, Guest: 80, Proto: "udp"},
		"127.0.0.1:8080:80": {HostIP: "127.0.0.1", Host: 8080, Guest: 80, Proto: "tcp"},
		"0.0.0.0:8080:80":   {Host: 8080, Guest: 80, Proto: "tcp"}, // wildcard normalised
		":8080:80":          {Host: 8080, Guest: 80, Proto: "tcp"},
		"65535:65535":       {Host: 65535, Guest: 65535, Proto: "tcp"},
	}
	for in, want := range valid {
		got, err := ParsePort(in)
		if err != nil {
			t.Errorf("ParsePort(%q): %v", in, err)
			continue
		}
		if got.HostIP != want.HostIP || got.Host != want.Host || got.Guest != want.Guest || got.Proto != want.Proto {
			t.Errorf("ParsePort(%q) = %+v, want %+v", in, got, want)
		}
	}
	for _, in := range []string{
		"", "8080", "8080:", ":80", "0:80", "8080:0", "65536:80", "8080:65536",
		"8080:80/", "8080:80/tcp/extra", "8080:80/sctp", "+8080:80", " 8080:80",
		"08080:80", "8080:080", "-1:80", "999.0.0.1:8080:80", "example.com:8080:80",
		"[::1]:8080:80", "127.000.0.1:8080:80", "127.0.0.1:8080", "127.0.0.1:8080:80:90",
	} {
		if _, err := ParsePort(in); err == nil {
			t.Errorf("ParsePort(%q) accepted, want error", in)
		}
	}
}

func TestPortsConflictBindIPs(t *testing.T) {
	loop1 := PortMap{HostIP: "127.0.0.1", Host: 8080, Guest: 80, Proto: "tcp"}
	loop2 := PortMap{HostIP: "127.0.0.2", Host: 8080, Guest: 80, Proto: "tcp"}
	wild := PortMap{Host: 8080, Guest: 80, Proto: "tcp"}
	legacyWild := PortMap{HostIP: "0.0.0.0", Host: 8080, Guest: 80, Proto: "tcp"}
	udp := PortMap{HostIP: "127.0.0.1", Host: 8080, Guest: 80, Proto: "udp"}
	other := PortMap{HostIP: "127.0.0.1", Host: 8081, Guest: 80, Proto: "tcp"}

	if PortsConflict(loop1, loop2) {
		t.Error("same port on different bind IPs must not conflict")
	}
	if !PortsConflict(loop1, loop1) || !PortsConflict(wild, loop1) ||
		!PortsConflict(loop1, wild) || !PortsConflict(legacyWild, loop2) ||
		!PortsConflict(wild, wild) {
		t.Error("same/wildcard bind must conflict")
	}
	if PortsConflict(loop1, udp) || PortsConflict(loop1, other) {
		t.Error("different proto or host port must not conflict")
	}
}

func TestRemovePortRulesInvalidHandles(t *testing.T) {
	// Invalid handles are reported without invoking nft, and one bad
	// handle does not stop the rest from being attempted.
	err := RemovePortRules(PortMap{Handles: []string{"bogus", "prerouting:notanumber", "output:"}})
	if err == nil {
		t.Fatal("expected error for invalid handles")
	}
	if err := RemovePortRules(PortMap{}); err != nil {
		t.Fatalf("no handles should be a no-op: %v", err)
	}
}

func TestPortRulesUpNilNetwork(t *testing.T) {
	if _, err := PortRulesUp([]PortMap{{Host: 8080, Guest: 80, Proto: "tcp"}}, "10.44.0.2", nil); err == nil {
		t.Fatal("expected error publishing without a network")
	}
	if _, err := PortRulesUp(nil, "10.44.0.2", nil); err != nil {
		t.Fatalf("no ports should be a no-op: %v", err)
	}
}
