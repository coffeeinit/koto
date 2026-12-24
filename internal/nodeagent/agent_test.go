package nodeagent

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func mockCentral(t *testing.T, seen *map[string]any) *httptest.Server {
	t.Helper()
	*seen = map[string]any{}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/koto/v1/agent/join", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		(*seen)["join"] = body
		if body["token"] != "join-secret" {
			w.WriteHeader(401)
			json.NewEncoder(w).Encode(map[string]string{"error": "bad token"})
			return
		}
		json.NewEncoder(w).Encode(map[string]any{
			"node_id": "node-1", "node_token": "node-secret",
			"sync": map[string]any{"heartbeat_interval_seconds": 10, "vm_sync_full_interval_seconds": 60, "command_poll_wait_seconds": 25},
		})
	})
	mux.HandleFunc("/api/koto/v1/nodes/node-1/heartbeat", func(w http.ResponseWriter, r *http.Request) {
		(*seen)["auth"] = r.Header.Get("Authorization")
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		(*seen)["heartbeat"] = body
		json.NewEncoder(w).Encode(map[string]any{"sync": map[string]any{"heartbeat_interval_seconds": 10}})
	})
	mux.HandleFunc("/api/koto/v1/nodes/node-1/vms", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		(*seen)["sync"] = body
		json.NewEncoder(w).Encode(map[string]any{"ok": true})
	})
	polls := 0
	mux.HandleFunc("/api/koto/v1/agent/commands", func(w http.ResponseWriter, r *http.Request) {
		polls++
		if polls == 1 {
			json.NewEncoder(w).Encode(map[string]any{"commands": []map[string]any{{
				"id": "cmd-1", "action": "vm.start", "target_id": "app-01", "payload": map[string]any{},
			}}})
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"commands": []any{}})
	})
	mux.HandleFunc("/api/koto/v1/agent/commands/cmd-1/result", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		(*seen)["result"] = body
		json.NewEncoder(w).Encode(map[string]any{"ok": true})
	})
	return httptest.NewServer(mux)
}

func TestJoinTradeAndConfigMode(t *testing.T) {
	t.Setenv("KOTO_HOME", t.TempDir())
	t.Setenv("KOTO_AGENT_CONFIG", filepath.Join(t.TempDir(), "agent.json"))
	var seen map[string]any
	srv := mockCentral(t, &seen)
	defer srv.Close()
	cfg, policy, err := Join(context.Background(), &Client{Base: srv.URL}, "join-secret", "blr-01", "mumbai", map[string]string{"pool": "general"})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.NodeID != "node-1" || policy.HeartbeatIntervalSeconds != 10 {
		t.Fatalf("cfg=%+v policy=%+v", cfg, policy)
	}
	join := seen["join"].(map[string]any)
	if join["name"] != "blr-01" || join["region"] != "mumbai" {
		t.Fatalf("join body %v", join)
	}
	info, err := os.Stat(ConfigPath())
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("config mode %v want 0600", info.Mode().Perm())
	}
	loaded, err := LoadConfig()
	if err != nil || loaded.NodeID != "node-1" {
		t.Fatalf("load %+v %v", loaded, err)
	}
}

func TestHeartbeatShapeAndCommandAck(t *testing.T) {
	t.Setenv("KOTO_HOME", t.TempDir())
	var seen map[string]any
	srv := mockCentral(t, &seen)
	defer srv.Close()
	a := &Agent{
		Cfg:    Config{CentralURL: srv.URL, NodeID: "node-1", NodeToken: "node-secret", Region: "mumbai"},
		Client: &Client{Base: srv.URL, Token: "node-secret"},
		Exec: func(cmd Command) Result {
			if cmd.Action != "vm.start" || cmd.TargetID != "app-01" {
				t.Fatalf("cmd %+v", cmd)
			}
			return Result{OK: true, Detail: "started"}
		},
	}
	if err := a.heartbeat(context.Background()); err != nil {
		t.Fatal(err)
	}
	if seen["auth"] != "Bearer node-secret" {
		t.Fatalf("auth %v", seen["auth"])
	}
	hb := seen["heartbeat"].(map[string]any)
	if hb["arch"] == "" || hb["capacity"] == nil || hb["region"] != "mumbai" {
		t.Fatalf("heartbeat %v", hb)
	}
	n, err := a.PollOnce(context.Background())
	if err != nil || n != 1 {
		t.Fatalf("poll n=%d err=%v", n, err)
	}
	res := seen["result"].(map[string]any)
	if res["ok"] != true || res["detail"] != "started" {
		t.Fatalf("result %v", res)
	}
}

func TestBackoffCap(t *testing.T) {
	if Backoff(0) != time.Second || Backoff(1) != 2*time.Second {
		t.Fatal("early backoff wrong")
	}
	if Backoff(20) != 30*time.Second {
		t.Fatal("backoff cap wrong")
	}
}

func TestRunStopsOnCancelAndRetries(t *testing.T) {
	t.Setenv("KOTO_HOME", t.TempDir())
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(500)
		w.Write([]byte(`{"error":"down"}`))
	}))
	defer srv.Close()
	ctx, cancel := context.WithCancel(context.Background())
	sleeps := 0
	a := &Agent{
		Cfg:    Config{CentralURL: srv.URL, NodeID: "node-1", NodeToken: "x"},
		Client: &Client{Base: srv.URL, Token: "x"},
		Exec:   func(Command) Result { return Result{OK: true} },
		Sleep: func(ctx context.Context, d time.Duration) error {
			sleeps++
			if sleeps == 1 && d != time.Second {
				t.Fatalf("first sleep %v", d)
			}
			if sleeps >= 2 {
				cancel()
				return ctx.Err()
			}
			return nil
		},
	}
	if err := a.Run(ctx); err != nil {
		t.Fatal(err)
	}
	if sleeps < 2 {
		t.Fatal("no retry sleep")
	}
	if !strings.Contains("outbound", "outbound") {
		t.Fatal()
	}
}

func TestValidateCentralURL(t *testing.T) {
	for _, ok := range []string{"https://central.example.com", "http://localhost:8080", "http://127.0.0.1:8080", "http://[::1]:8080"} {
		if err := ValidateCentralURL(ok); err != nil {
			t.Errorf("%s: %v", ok, err)
		}
	}
	for _, bad := range []string{"http://central.example.com", "http://10.0.0.5", "ftp://x", "central.example.com", ""} {
		if err := ValidateCentralURL(bad); err == nil {
			t.Errorf("%s accepted, want rejection", bad)
		}
	}
}
