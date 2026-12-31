package web

import (
	"net/http"
	"testing"
	"time"

	"github.com/ScotMesh/RepeaterTastic/internal/mesh"
)

func TestRequestsWaypointsAndNeighbours(t *testing.T) {
	env := newTestEnv(t, nil)
	tok := env.signIn(t)
	env.host.DB.Update(0xa1, func(e *mesh.NodeEntry) {
		e.LastHeard, e.NeighborsAt = time.Now(), time.Now()
		e.Neighbors = []mesh.Neighbor{{Num: 0xa2, SNR: 3}}
	})
	_, _, list := call(t, env.srv, "GET", "/api/v1/nodes?radio=all", tok, nil)
	found := false
	for _, x := range list {
		n := x.(map[string]any)
		if n["node_id"] == "!000000a1" {
			near := n["neighbors"].([]any)
			found = len(near) == 1 && near[0].(map[string]any)["node_id"] == "!000000a2" && n["neighbors_at"] != nil
		}
	}
	if !found {
		t.Fatalf("no neighbours in %v", list)
	}
	if code, _, w := call(t, env.srv, "GET", "/api/v1/waypoints", tok, nil); code != 200 || len(w) != 0 {
		t.Fatalf("waypoints: %d %v", code, w)
	}
	// This relay has no node behind it: the request fails, and says so.
	if code, _, _ := call(t, env.srv, "POST", "/api/v1/nodes/!000000a1/request-position", tok, map[string]any{}); code != http.StatusBadGateway {
		t.Fatalf("request without a node: %d", code)
	}
	if code, _, _ := call(t, env.srv, "POST", "/api/v1/nodes/!000000a1/request-telemetry", tok, map[string]any{}); code != http.StatusConflict {
		t.Fatalf("telemetry without a key: %d", code)
	}
	if code, _, _ := call(t, env.srv, "POST", "/api/v1/nodes/!000000a1/request-position", tok, map[string]any{}); code != http.StatusTooManyRequests {
		t.Fatalf("second request: %d", code)
	}
	if code, _, _ := call(t, env.srv, "POST", "/api/v1/nodes/!000000a1/request-telemetry", tok, map[string]any{"from": "!00000bad"}); code != http.StatusBadRequest {
		t.Fatalf("from a stranger: %d", code)
	}
}
