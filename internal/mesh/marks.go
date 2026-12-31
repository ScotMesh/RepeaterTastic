package mesh

import (
	"encoding/json"
	"errors"
	"os"
	"sync"

	pb "github.com/ScotMesh/RepeaterTastic/api/meshtastic"
	"github.com/ScotMesh/RepeaterTastic/internal/wire"
)

// Mark is what the operator has said about a node.
type Mark struct {
	Favorite bool `json:"favorite,omitempty"` // starred: sorts first and is never cleaned up
	Ignored  bool `json:"ignored,omitempty"`  // nothing it sends is received, relayed or passed on
	Muted    bool `json:"muted,omitempty"`    // still received, but its messages don't count as unread
}

// MarkChange sets the marks that aren't nil.
type MarkChange struct {
	Favorite *bool `json:"favorite"`
	Ignored  *bool `json:"ignored"`
	Muted    *bool `json:"muted"`
}

// Marks are the site's marked nodes: one list for every radio, identity and app.
type Marks struct {
	mu       sync.RWMutex
	path     string // "" = memory only
	nodes    map[uint32]Mark
	imported map[uint32]bool // identities whose node's own marks have been taken over
	// forgotten holds when nodes were removed, so a meshtasticd still listing one can't bring it back.
	forgotten map[uint32]int64
}

type marksFile struct {
	Nodes     map[string]Mark  `json:"nodes"`
	Imported  []string         `json:"imported"`
	Forgotten map[string]int64 `json:"forgotten,omitempty"`
}

// NewMarks is an empty list kept in memory.
func NewMarks() *Marks {
	return &Marks{nodes: map[uint32]Mark{}, imported: map[uint32]bool{}, forgotten: map[uint32]int64{}}
}

// LoadMarks reads the list saved at path, which later changes are written to.
func LoadMarks(path string) (*Marks, error) {
	m := NewMarks()
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		m.path = path
		return m, nil
	}
	if err != nil {
		return m, err
	}
	var f marksFile
	if err := json.Unmarshal(b, &f); err != nil {
		return m, err // and never overwrite a list that can't be read
	}
	m.path = path
	for id, mark := range f.Nodes {
		if num, err := wire.ParseNodeID(id); err == nil {
			m.nodes[num] = mark
		}
	}
	for _, id := range f.Imported {
		if num, err := wire.ParseNodeID(id); err == nil {
			m.imported[num] = true
		}
	}
	for id, at := range f.Forgotten {
		if num, err := wire.ParseNodeID(id); err == nil {
			m.forgotten[num] = at
		}
	}
	return m, nil
}

// Get is a node's mark, zero when it has none.
func (m *Marks) Get(num uint32) Mark {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.nodes[num]
}

// All is a copy of every mark.
func (m *Marks) All() map[uint32]Mark {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make(map[uint32]Mark, len(m.nodes))
	for k, v := range m.nodes {
		out[k] = v
	}
	return out
}

// apply changes a mark. Starring and ignoring exclude each other: the newer one wins.
func (k Mark) apply(c MarkChange) Mark {
	if c.Favorite != nil {
		k.Favorite = *c.Favorite
		k.Ignored = k.Ignored && !k.Favorite
	}
	if c.Ignored != nil {
		k.Ignored = *c.Ignored
		k.Favorite = k.Favorite && !k.Ignored
	}
	if c.Muted != nil {
		k.Muted = *c.Muted
	}
	return k
}

// set changes a node's mark and saves the list. The change is undone if it can't be saved.
func (m *Marks) set(num uint32, c MarkChange) (Mark, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	was := m.nodes[num]
	k := was.apply(c)
	m.put(num, k)
	if err := m.save(); err != nil {
		m.put(num, was)
		return was, err
	}
	return k, nil
}

func (m *Marks) put(num uint32, k Mark) {
	if k == (Mark{}) {
		delete(m.nodes, num)
		return
	}
	m.nodes[num] = k
}

// adopt takes over the marks a node already held, once per identity, adding to the list and never
// removing from it. A relay's favourites are its relay priorities, not stars, so they stay out.
// skip says which nodes can't be marked.
func (m *Marks) adopt(owner uint32, relay bool, nodes []*pb.NodeInfo, skip func(uint32) bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.imported[owner] {
		return nil
	}
	for _, n := range nodes {
		if skip(n.GetNum()) {
			continue
		}
		k := m.nodes[n.GetNum()]
		k.Ignored = k.Ignored || n.GetIsIgnored() && !k.Favorite
		k.Favorite = k.Favorite || n.GetIsFavorite() && !relay && !k.Ignored
		k.Muted = k.Muted || n.GetIsMuted()
		m.put(n.GetNum(), k)
	}
	m.imported[owner] = true
	return m.save()
}

// save writes the list. Called with m.mu held.
func (m *Marks) save() error {
	if m.path == "" {
		return nil
	}
	f := marksFile{Nodes: make(map[string]Mark, len(m.nodes)), Imported: []string{}, Forgotten: make(map[string]int64, len(m.forgotten))}
	for num, at := range m.forgotten {
		f.Forgotten[wire.NodeID(num)] = at
	}
	for num, k := range m.nodes {
		f.Nodes[wire.NodeID(num)] = k
	}
	for num := range m.imported {
		f.Imported = append(f.Imported, wire.NodeID(num))
	}
	return writeJSONAtomic(m.path, f)
}

// ErrOwnNode is returned for marking one of the site's own identities.
var ErrOwnNode = errors.New("that node is one of this site's own identities")

// MarkApplier is a node that keeps marks of its own, to be brought in line when one changes.
type MarkApplier interface{ MarkChanged(num uint32) }

// SetMarks shares one list between the radios of a site. Call it before the host runs.
func (h *Host) SetMarks(m *Marks) {
	h.marks = m
	h.DB.marks = m
	h.Messages.muted = func(id string) bool {
		num, err := wire.ParseNodeID(id)
		return err == nil && m.Get(num).Muted
	}
}

// Marks is the site's list of marked nodes.
func (h *Host) Marks() *Marks { return h.marks }

// Ignored reports whether the operator has blocked a node.
func (h *Host) Ignored(num uint32) bool {
	return h.marks.Get(num).Ignored && !h.SiteIdentity(num)
}

// SetMark stars, ignores or mutes a node for the whole site, heard of or not.
func (h *Host) SetMark(num uint32, c MarkChange) (Mark, error) {
	if num < wire.NumReserved || num == wire.Broadcast {
		return Mark{}, errors.New("that isn't a node")
	}
	if h.SiteIdentity(num) {
		return Mark{}, ErrOwnNode
	}
	k, err := h.marks.set(num, c)
	if err != nil {
		return k, err
	}
	if k != (Mark{}) {
		h.DB.Update(num, func(*NodeEntry) {}) // so a node not heard yet is listed too
	}
	for _, o := range h.siteHosts() {
		for _, a := range o.configAppliers() {
			if ma, ok := a.(MarkApplier); ok {
				ma.MarkChanged(num)
			}
		}
		if _, known := o.DB.Get(num); known {
			o.Bus.Publish(Event{Type: "node", Data: wire.NodeID(num)})
		}
	}
	return k, nil
}

// siteHosts is every radio of the site, this one alone when it hasn't joined others.
func (h *Host) siteHosts() []*Host {
	if s := h.site.Load(); s != nil {
		return s.hosts
	}
	return []*Host{h}
}
