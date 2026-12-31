package mesh

import (
	"encoding/json"
	"errors"
	"os"
	"slices"
	"sync"
	"time"

	"google.golang.org/protobuf/proto"

	pb "github.com/ScotMesh/RepeaterTastic/api/meshtastic"
	"github.com/ScotMesh/RepeaterTastic/internal/wire"
)

// maxWaypoints bounds the list; the ones heard longest ago go first.
const maxWaypoints = 200

// Waypoint is a place somebody shared on a channel we can read.
type Waypoint struct {
	ID          uint32  `json:"id"`
	From        string  `json:"from"`
	Name        string  `json:"name"`
	Description string  `json:"description"`
	Icon        string  `json:"icon"` // an emoji, or ""
	Lat         float64 `json:"lat"`
	Lon         float64 `json:"lon"`
	Expire      int64   `json:"expire"`              // ms; 0 = never
	Time        int64   `json:"time"`                // when we last heard it, ms
	LockedTo    string  `json:"locked_to,omitempty"` // the only node that may change it
}

func (w Waypoint) expired(now time.Time) bool { return w.Expire != 0 && w.Expire <= now.UnixMilli() }

// Waypoints are the places a radio has heard of.
type Waypoints struct {
	mu    sync.Mutex
	list  []Waypoint // oldest heard first
	dirty bool
}

// List is every waypoint that hasn't expired.
func (s *Waypoints) List(now time.Time) []Waypoint {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.DeleteFunc(slices.Clone(s.list), func(w Waypoint) bool { return w.expired(now) })
}

// put adds or replaces a waypoint. One that has expired is removed: that is how apps delete them.
// It reports whether the change was allowed.
func (s *Waypoints) put(w Waypoint, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, x := range s.list {
		if x.ID == w.ID && x.LockedTo != "" && x.LockedTo != w.From {
			return false
		}
	}
	s.list = slices.DeleteFunc(s.list, func(x Waypoint) bool { return x.ID == w.ID || x.expired(now) })
	if !w.expired(now) {
		s.list = append(s.list, w)
	}
	if n := len(s.list) - maxWaypoints; n > 0 {
		s.list = slices.Delete(s.list, 0, n)
	}
	s.dirty = true
	return true
}

// Save writes the list when it changed.
func (s *Waypoints) Save(path string) error {
	s.mu.Lock()
	if !s.dirty {
		s.mu.Unlock()
		return nil
	}
	list := slices.Clone(s.list)
	s.dirty = false
	s.mu.Unlock()
	return writeJSONAtomic(path, list)
}

// Load reads a saved list; a missing file is an empty one.
func (s *Waypoints) Load(path string) error {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return json.Unmarshal(b, &s.list)
}

// sniffWaypoint records a waypoint. Only its owner can change a locked one.
func (h *Host) sniffWaypoint(from uint32, payload []byte, now time.Time) {
	m := &pb.Waypoint{}
	if proto.Unmarshal(payload, m) != nil || m.Id == 0 || m.LockedTo != 0 && m.LockedTo != from {
		return
	}
	w := Waypoint{ID: m.Id, From: wire.NodeID(from), Name: m.Name, Description: m.Description,
		Lat: float64(m.GetLatitudeI()) / 1e7, Lon: float64(m.GetLongitudeI()) / 1e7, Expire: int64(m.Expire) * 1000, Time: now.UnixMilli()}
	if m.LockedTo != 0 {
		w.LockedTo = wire.NodeID(m.LockedTo)
	}
	if m.Icon != 0 {
		w.Icon = string(rune(m.Icon))
	}
	if w.Lat == 0 && w.Lon == 0 && !w.expired(now) {
		return
	}
	if h.Waypoints.put(w, now) {
		h.Bus.Publish(Event{Type: "waypoint", Data: w})
	}
}

// Neighbor is a node another node hears directly, by its own account.
type Neighbor struct {
	Num uint32  `json:"num"`
	SNR float32 `json:"snr"`
}

// sniffNeighbors records which nodes a node says it hears.
func (h *Host) sniffNeighbors(from uint32, payload []byte, now time.Time) {
	m := &pb.NeighborInfo{}
	if proto.Unmarshal(payload, m) != nil || m.NodeId != 0 && m.NodeId != from {
		return
	}
	var list []Neighbor
	for _, n := range m.Neighbors {
		if n.NodeId != 0 { // the firmware sends a lone zero entry as a dummy
			list = append(list, Neighbor{Num: n.NodeId, SNR: n.Snr})
		}
	}
	h.DB.Update(from, func(e *NodeEntry) { e.Neighbors, e.NeighborsAt = list, now })
	h.Bus.Publish(Event{Type: "node", Data: wire.NodeID(from)})
}
