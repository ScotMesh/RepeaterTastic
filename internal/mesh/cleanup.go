package mesh

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"sync"
	"time"
)

// DefaultCleanupDays is how long a node may go unheard before a clean-up removes it.
const DefaultCleanupDays = 7

// Cleanup says which nodes a clean-up removes from the node lists.
type Cleanup struct {
	Auto     bool `yaml:"auto,omitempty" json:"auto"`           // clean up once a day
	Days     int  `yaml:"days,omitempty" json:"days"`           // not heard for this long (0 = 7)
	NoName   bool `yaml:"no_name,omitempty" json:"no_name"`     // and any node without a name
	MQTTOnly bool `yaml:"mqtt_only,omitempty" json:"mqtt_only"` // and any node heard only over MQTT
}

// WithDefaults fills in the days.
func (c Cleanup) WithDefaults() Cleanup {
	if c.Days == 0 {
		c.Days = DefaultCleanupDays
	}
	return c
}

// Validate checks the days.
func (c Cleanup) Validate() error {
	if c.Days < 0 || c.Days > 365 {
		return errors.New("clean-up days must be between 1 and 365")
	}
	return nil
}

// protected reports whether a node is never cleaned up: marked by the operator, a relay priority
// or one of our own.
func (h *Host) protected(num uint32) bool {
	k := h.marks.Get(num)
	if k.Favorite || k.Ignored || h.SiteIdentity(num) {
		return true
	}
	for _, o := range h.siteHosts() {
		if slices.Contains(o.Config().Favorites, num) {
			return true
		}
	}
	return false
}

// Stale lists the nodes c would remove, going by the last time any radio of the site heard them.
func (h *Host) Stale(c Cleanup, now time.Time) []uint32 {
	c = c.WithDefaults()
	type seen struct {
		at          time.Time
		named, lora bool
	}
	nodes := map[uint32]*seen{}
	for _, o := range h.siteHosts() {
		for _, e := range o.DB.Snapshot() {
			s := nodes[e.Num]
			if s == nil {
				s = &seen{}
				nodes[e.Num] = s
			}
			if e.LastHeard.After(s.at) {
				s.at = e.LastHeard
			}
			s.named = s.named || e.User.GetLongName() != ""
			s.lora = s.lora || !e.ViaMQTT
		}
	}
	cutoff := now.Add(-time.Duration(c.Days) * 24 * time.Hour)
	var out []uint32
	for num, s := range nodes {
		if (s.at.Before(cutoff) || c.NoName && !s.named || c.MQTTOnly && !s.lora) && !h.protected(num) {
			out = append(out, num)
		}
	}
	slices.Sort(out)
	return out
}

// Forgetter is a node with a node list of its own, to be cleared of the nodes the site forgot.
type Forgetter interface{ NodesForgotten() }

// Forget removes nodes from every radio and identity of the site until they are heard again, and
// reports how many. Starred, ignored and own nodes and relay priorities stay.
func (h *Host) Forget(nums []uint32) (int, error) {
	nums = slices.DeleteFunc(slices.Clone(nums), h.protected)
	if len(nums) == 0 {
		return 0, nil
	}
	if err := h.marks.forget(nums, time.Now()); err != nil {
		return 0, err
	}
	for _, o := range h.siteHosts() {
		for _, num := range nums {
			o.DB.Delete(num)
		}
		for _, a := range o.configAppliers() {
			if f, ok := a.(Forgetter); ok {
				f.NodesForgotten()
			}
		}
	}
	return len(nums), nil
}

// forgottenSince reports whether a node was forgotten and hasn't been heard since heard.
func (m *Marks) forgottenSince(num uint32, heard uint32) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	at, ok := m.forgotten[num]
	return ok && int64(heard) <= at
}

// Forgotten reports whether the site forgot a node after it was last heard (a Unix time).
func (h *Host) Forgotten(num, heard uint32) bool {
	return h.marks.forgottenSince(num, heard) && !h.protected(num)
}

// forgottenFor is how long a forgotten node is kept in mind, for a meshtasticd that was off.
const forgottenFor = 180 * 24 * time.Hour

func (m *Marks) forget(nums []uint32, now time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for num, at := range m.forgotten {
		if now.Sub(time.Unix(at, 0)) > forgottenFor {
			delete(m.forgotten, num)
		}
	}
	for _, num := range nums {
		m.forgotten[num] = now.Unix()
	}
	return m.save()
}

// Remember takes a node off the forgotten list, for a contact added on purpose.
func (m *Marks) Remember(num uint32) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.forgotten[num]; !ok {
		return nil
	}
	delete(m.forgotten, num)
	return m.save()
}

// Cleaner runs the automatic clean-up of a site.
type Cleaner struct {
	host *Host // any radio of the site
	log  *slog.Logger
	mu   sync.Mutex
	c    Cleanup
}

func NewCleaner(h *Host, c Cleanup, log *slog.Logger) *Cleaner {
	return &Cleaner{host: h, c: c, log: log}
}

// Settings are the clean-up's settings, defaults filled in.
func (c *Cleaner) Settings() Cleanup {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.c.WithDefaults()
}

// Set changes the settings straight away.
func (c *Cleaner) Set(s Cleanup) {
	c.mu.Lock()
	c.c = s
	c.mu.Unlock()
}

// cleanupEvery is how often the automatic clean-up runs, the first time an hour after the start,
// when the nodes on the air have been heard again.
const (
	cleanupFirst = time.Hour
	cleanupEvery = 24 * time.Hour
)

// Run cleans up once a day, while that is turned on, until ctx ends.
func (c *Cleaner) Run(ctx context.Context) {
	t := time.NewTimer(cleanupFirst)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			c.once(time.Now())
			t.Reset(cleanupEvery)
		}
	}
}

// once does the automatic clean-up. Named nodes never heard are left alone: they are contacts
// somebody added.
func (c *Cleaner) once(now time.Time) {
	s := c.Settings()
	if !s.Auto {
		return
	}
	nums := slices.DeleteFunc(c.host.Stale(s, now), func(num uint32) bool {
		return c.host.contactOnly(num)
	})
	n, err := c.host.Forget(nums)
	switch {
	case err != nil:
		c.log.Warn("cleaning up old nodes", "err", err)
	case n > 0:
		c.log.Info("cleaned up old nodes", "removed", n, "days", s.Days)
	}
}

// contactOnly reports whether a node has a name but was never heard by any radio.
func (h *Host) contactOnly(num uint32) bool {
	named := false
	for _, o := range h.siteHosts() {
		if e, ok := o.DB.Get(num); ok {
			if !e.LastHeard.IsZero() {
				return false
			}
			named = named || e.User.GetLongName() != ""
		}
	}
	return named
}

func (h *Host) configAppliers() []ConfigApplier {
	h.cfgMu.RLock()
	defer h.cfgMu.RUnlock()
	return slices.Clone(h.appliers)
}
