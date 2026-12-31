// The node DB: nodes, sightings, traceroutes and NodeInfo requests.

package web

import (
	"context"
	"errors"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	pb "github.com/ScotMesh/RepeaterTastic/api/meshtastic"
	"github.com/ScotMesh/RepeaterTastic/internal/mesh"
	"github.com/ScotMesh/RepeaterTastic/internal/wire"
)

type traceWait struct {
	mu      sync.Mutex
	pending map[string]time.Time // identity|target → deadline
}

func (s *Server) watchTraceroutes(ctx context.Context, rc *radioCtx) {
	events, unsub := rc.host.Bus.Subscribe(64)
	defer unsub()
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case e, ok := <-events:
			if !ok {
				return
			}
			if tr, ok := e.Data.(mesh.TracerouteResult); ok && e.Type == "traceroute" {
				s.traces.mu.Lock()
				delete(s.traces.pending, tr.Identity+"|"+tr.Target)
				s.traces.mu.Unlock()
			}
		case now := <-t.C:
			s.expireTraceroutes(rc, now)
		}
	}
}

// expireTraceroutes reports this radio's traceroutes that got no answer in time as failed.
func (s *Server) expireTraceroutes(rc *radioCtx, now time.Time) {
	s.traces.mu.Lock()
	defer s.traces.mu.Unlock()
	for k, deadline := range s.traces.pending {
		if !now.After(deadline) {
			continue
		}
		parts := strings.SplitN(k, "|", 2)
		if num, err := wire.ParseNodeID(parts[0]); err != nil || rc.host.Identity(num) == nil {
			continue // another radio's traceroute
		}
		delete(s.traces.pending, k)
		rc.host.Bus.Publish(mesh.Event{Type: "traceroute", Data: map[string]any{
			"identity": parts[0], "target": parts[1], "route": []string{}, "snr_towards": []float64{},
			"route_back": []string{}, "snr_back": []float64{}, "error": "no response within 60 s"}})
	}
}

func (s *Server) expectTraceroute(from, target string) {
	s.traces.mu.Lock()
	s.traces.pending[from+"|"+target] = time.Now().Add(60 * time.Second)
	s.traces.mu.Unlock()
}

func nodeJSON(e mesh.NodeEntry, knownBy []string) map[string]any {
	n := map[string]any{"node_id": wire.NodeID(e.Num), "node_num": e.Num, "has_public_key": e.PublicKey() != nil,
		"snr": nil, "rssi": nil, "via_mqtt": e.ViaMQTT, "local": e.Local, "favorite": e.Favorite, "ignored": e.Ignored, "muted": e.Muted,
		"last_heard": nil, "hops_away": nil, "next_hop": nil}
	// Signal is only measured for nodes heard directly (as in the firmware); for relayed,
	// MQTT and local nodes 0/0 means "unknown", not a 0 dB link.
	if !e.Local && e.HopsAway == 0 && e.RSSI != 0 {
		n["snr"], n["rssi"] = e.SNR, e.RSSI
	}
	setNodeUser(n, e)
	if !e.LastHeard.IsZero() {
		n["last_heard"] = e.LastHeard.UnixMilli()
	}
	if e.HopsAway >= 0 {
		n["hops_away"] = e.HopsAway
	}
	if e.NextHop != 0 {
		n["next_hop"] = e.NextHop
	}
	n["position"] = nodePositionJSON(e.Position)
	n["telemetry"] = nodeTelemetryJSON(e.Metrics)
	n["known_by"] = knownBy
	n["neighbors"], n["neighbors_at"] = neighborsJSON(e), nil
	if !e.NeighborsAt.IsZero() {
		n["neighbors_at"] = e.NeighborsAt.UnixMilli()
	}
	if e.Local {
		n["known_by"] = []string{}
	}
	return n
}

// setNodeUser fills a node's names, hardware and role.
func setNodeUser(n map[string]any, e mesh.NodeEntry) {
	if e.User != nil {
		n["long_name"], n["short_name"], n["hw_model"], n["role"] = e.User.LongName, e.User.ShortName, e.User.HwModel.String(), e.User.Role.String()
		n["has_user"] = true
		return
	}
	// Heard but no NodeInfo yet: the firmware's own placeholder names, so every
	// node always has the fields the GUI sorts and filters on.
	id := wire.NodeID(e.Num)
	short := id[len(id)-4:]
	n["long_name"], n["short_name"], n["hw_model"], n["role"] = "Meshtastic "+short, short,
		pb.HardwareModel_UNSET.String(), pb.Config_DeviceConfig_CLIENT.String()
	n["has_user"] = false
}

// nodePositionJSON is a node's position, or nil if it has none (0,0 counts as none).
func nodePositionJSON(p *pb.Position) any {
	if p == nil || (p.GetLatitudeI() == 0 && p.GetLongitudeI() == 0) {
		return nil
	}
	return map[string]any{"lat": float64(p.GetLatitudeI()) / 1e7, "lon": float64(p.GetLongitudeI()) / 1e7,
		"alt": p.GetAltitude(), "time": int64(p.Time) * 1000}
}

// nodeTelemetryJSON is a node's device metrics, or nil if it has sent none.
func nodeTelemetryJSON(m *pb.DeviceMetrics) any {
	if m == nil {
		return nil
	}
	return map[string]any{"battery": m.GetBatteryLevel(), "voltage": m.GetVoltage(),
		"channel_util": m.GetChannelUtilization(), "air_util_tx": m.GetAirUtilTx()}
}

// neighborsJSON is the nodes a node says it hears.
func neighborsJSON(e mesh.NodeEntry) []map[string]any {
	out := make([]map[string]any, 0, len(e.Neighbors))
	for _, n := range e.Neighbors {
		out = append(out, map[string]any{"node_id": wire.NodeID(n.Num), "snr": n.SNR})
	}
	return out
}

// listWaypoints is GET /waypoints: what any radio has heard, each as last heard.
func (s *Server) listWaypoints(w http.ResponseWriter, _ *http.Request) {
	byID := map[uint32]mesh.Waypoint{}
	for _, rc := range s.radios {
		for _, p := range rc.host.Waypoints.List(time.Now()) {
			if old, ok := byID[p.ID]; !ok || p.Time > old.Time {
				byID[p.ID] = p
			}
		}
	}
	out := make([]mesh.Waypoint, 0, len(byID))
	for _, p := range byID {
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Time > out[j].Time })
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) localIDs(h *mesh.Host) []string {
	var ids []string
	for _, id := range h.Identities() {
		if id.Enabled {
			ids = append(ids, id.NodeID())
		}
	}
	return ids
}

func (s *Server) listNodes(w http.ResponseWriter, r *http.Request) {
	radios := s.radiosFor(r)
	if len(radios) == 1 {
		out := []map[string]any{}
		known := s.localIDs(radios[0].host)
		for _, e := range radios[0].host.DB.Snapshot() {
			n := nodeJSON(e, known)
			n["heard_by"] = heardBy(e, radios[0].id)
			out = append(out, n)
		}
		writeJSON(w, http.StatusOK, out)
		return
	}
	writeJSON(w, http.StatusOK, s.siteNodes(radios))
}

// heardBy lists the radio as one that heard the node, unless the node is one of its own.
func heardBy(e mesh.NodeEntry, radio string) []string {
	if e.Local || e.LastHeard.IsZero() {
		return []string{}
	}
	return []string{radio}
}

// siteNodes merges the radios' node DBs: each node as its freshest radio knows it, with every
// radio that heard it and every identity that knows it.
func (s *Server) siteNodes(radios []*radioCtx, only ...uint32) []map[string]any {
	type merged struct {
		e     mesh.NodeEntry
		heard []string
		known []string
	}
	byNum := map[uint32]*merged{}
	var order []uint32
	for _, rc := range radios {
		known := s.localIDs(rc.host)
		for _, e := range rc.host.DB.Snapshot() {
			if len(only) > 0 && e.Num != only[0] {
				continue
			}
			m := byNum[e.Num]
			if m == nil {
				m = &merged{e: e, heard: []string{}, known: []string{}}
				byNum[e.Num] = m
				order = append(order, e.Num)
			} else {
				near, at := m.e.Neighbors, m.e.NeighborsAt
				if e.NeighborsAt.After(at) {
					near, at = e.Neighbors, e.NeighborsAt
				}
				if e.LastHeard.After(m.e.LastHeard) || (e.Local && !m.e.Local) {
					m.e = e
				}
				m.e.Neighbors, m.e.NeighborsAt = near, at
			}
			m.heard = append(m.heard, heardBy(e, rc.id)...)
			m.known = append(m.known, known...)
		}
	}
	out := make([]map[string]any, 0, len(order))
	for _, num := range order {
		m := byNum[num]
		n := nodeJSON(m.e, m.known)
		n["heard_by"] = m.heard
		out = append(out, n)
	}
	return out
}

func (s *Server) fromIdentity(w http.ResponseWriter, r *http.Request) (*mesh.Identity, uint32, bool) {
	target, err := wire.ParseNodeID(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad node id")
		return nil, 0, false
	}
	var req struct {
		From string `json:"from"`
	}
	if !readJSON(w, r, &req) {
		return nil, 0, false
	}
	var from *mesh.Identity
	if req.From == "" {
		from = s.hostFor(r).Relay()
	} else if n, err := wire.ParseNodeID(req.From); err == nil {
		from = s.hostFor(r).Identity(n)
	}
	if from == nil {
		writeError(w, http.StatusBadRequest, "from must be one of this host's identities")
		return nil, 0, false
	}
	return from, target, true
}

func (s *Server) traceroute(w http.ResponseWriter, r *http.Request) {
	from, target, ok := s.fromIdentity(w, r)
	if !ok {
		return
	}
	if err := s.hostFor(r).Traceroute(from, target); err != nil {
		writeError(w, http.StatusTooManyRequests, "traceroute not sent: "+err.Error())
		return
	}
	s.expectTraceroute(from.NodeID(), wire.NodeID(target))
	writeJSON(w, http.StatusAccepted, map[string]string{"status": "sent"})
}

func (s *Server) requestNodeInfo(w http.ResponseWriter, r *http.Request) {
	from, target, ok := s.fromIdentity(w, r)
	if !ok {
		return
	}
	s.hostFor(r).RequestNodeInfo(from, target)
	writeJSON(w, http.StatusAccepted, map[string]string{"status": "sent"})
}

// requestFrom is POST /nodes/{id}/request-position and request-telemetry.
func (s *Server) requestFrom(port pb.PortNum) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		from, target, ok := s.fromIdentity(w, r)
		if !ok {
			return
		}
		if err := s.hostFor(r).Request(from, target, port); err != nil {
			var re *mesh.RoutingError
			if errors.As(err, &re) && re.Reason == pb.Routing_RATE_LIMIT_EXCEEDED {
				writeError(w, http.StatusTooManyRequests, "one request every 30 seconds from each identity: try again shortly")
				return
			}
			if errors.Is(err, mesh.ErrNoKey) {
				writeError(w, http.StatusConflict, err.Error())
				return
			}
			writeError(w, http.StatusBadGateway, "not sent: "+err.Error())
			return
		}
		writeJSON(w, http.StatusAccepted, map[string]string{"status": "sent"})
	}
}

func (s *Server) deleteNode(w http.ResponseWriter, r *http.Request) {
	num, err := wire.ParseNodeID(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad node id")
		return
	}
	h := s.hostFor(r)
	if h.SiteIdentity(num) {
		writeError(w, http.StatusConflict, "that node is one of this host's identities; delete it under Identities")
		return
	}
	if h.Ignored(num) {
		writeError(w, http.StatusConflict, "that node is ignored; allow it first")
		return
	}
	off := false
	if h.Marks().Get(num) != (mesh.Mark{}) {
		_, err = h.SetMark(num, mesh.MarkChange{Favorite: &off, Muted: &off})
	}
	if err == nil {
		_, err = h.Forget([]uint32{num})
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "not saved: "+err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// markNode is PUT /nodes/{id}/marks: star, ignore or mute a node for the whole site.
func (s *Server) markNode(w http.ResponseWriter, r *http.Request) {
	num, err := wire.ParseNodeID(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "node id must look like !a1c40e07")
		return
	}
	var c mesh.MarkChange
	if !readJSON(w, r, &c) {
		return
	}
	h := s.hostFor(r)
	_, err = h.SetMark(num, c)
	switch {
	case errors.Is(err, mesh.ErrOwnNode):
		writeError(w, http.StatusConflict, err.Error())
	case err != nil:
		writeError(w, http.StatusInternalServerError, "not saved: "+err.Error())
	default:
		if list := s.siteNodes(s.radios, num); len(list) > 0 {
			writeJSON(w, http.StatusOK, list[0])
			return
		}
		e := mesh.NodeEntry{Num: num, HopsAway: -1}
		writeJSON(w, http.StatusOK, nodeJSON(e, []string{}))
	}
}

// nodeSightings is GET /nodes/{id}/sightings: what every radio knows about a node.
func (s *Server) nodeSightings(w http.ResponseWriter, r *http.Request) {
	num, err := wire.ParseNodeID(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "node id must look like !a1c40e07")
		return
	}
	out := []map[string]any{}
	for _, sg := range s.radios[0].host.Sightings(num) {
		name := sg.Radio
		if rc := s.radioByID(sg.Radio); rc != nil {
			name = rc.name
		}
		out = append(out, map[string]any{"radio_id": sg.Radio, "radio_name": name, "last_heard": sg.LastHeard.UnixMilli(),
			"snr": sg.SNR, "rssi": sg.RSSI, "hops_away": sg.HopsAway, "via_mqtt": sg.ViaMQTT})
	}
	writeJSON(w, http.StatusOK, out)
}
