package web

import (
	"net/http"
	"testing"
	"time"

	"github.com/ScotMesh/RepeaterTastic/internal/config"
	"github.com/ScotMesh/RepeaterTastic/internal/mesh"
)

func TestCleanup(t *testing.T) {
	env := newTestEnv(t, nil)
	tok := env.signIn(t)
	at := func(num uint32, days int) {
		env.host.DB.Update(num, func(e *mesh.NodeEntry) { e.LastHeard = time.Now().Add(-time.Duration(days) * 24 * time.Hour) })
	}
	at(0xa1, 10)
	at(0xa2, 4)
	const path = "/api/v1/nodes/cleanup"
	code, got, _ := call(t, env.srv, "GET", path, tok, nil)
	if code != 200 || got["settings"].(map[string]any)["days"] != float64(7) || got["settings"].(map[string]any)["auto"] != false || len(got["nodes"].([]any)) != 1 {
		t.Fatalf("defaults: %d %v", code, got)
	}
	want := map[string]any{"auto": true, "days": 3, "no_name": false, "mqtt_only": true}
	code, got, _ = call(t, env.srv, "PUT", path, tok, want)
	if code != 200 || len(got["nodes"].([]any)) != 2 {
		t.Fatalf("after a change: %d %v", code, got)
	}
	saved, err := config.Load(env.cfg.Path())
	if err != nil || saved.Cleanup != (mesh.Cleanup{Auto: true, Days: 3, MQTTOnly: true}) {
		t.Fatalf("saved %+v, %v", saved.Cleanup, err)
	}
	if code, _, _ := call(t, env.srv, "PUT", path, tok, map[string]any{"days": 1000}); code != 400 {
		t.Fatalf("1000 days: %d", code)
	}
	relay := env.host.Relay().NodeID()
	code, got, _ = call(t, env.srv, "POST", "/api/v1/nodes/forget", tok, map[string]any{"node_ids": []string{"!000000a1", relay}})
	if code != 200 || got["removed"] != float64(1) || got["kept"] != float64(1) {
		t.Fatalf("forget: %d %v", code, got)
	}
	if _, ok := env.host.DB.Get(0xa1); ok {
		t.Fatal("still listed")
	}
	if code, _, _ := call(t, env.srv, "POST", "/api/v1/nodes/forget", tok, map[string]any{"node_ids": []string{"x"}}); code != 400 {
		t.Fatalf("bad id: %d", code)
	}
	call(t, env.srv, "PUT", "/api/v1/nodes/!000000a2/marks", tok, map[string]any{"ignored": true})
	if code, _, _ := call(t, env.srv, "DELETE", "/api/v1/nodes/!000000a2", tok, nil); code != http.StatusConflict {
		t.Fatalf("forgetting an ignored node: %d", code)
	}
}
