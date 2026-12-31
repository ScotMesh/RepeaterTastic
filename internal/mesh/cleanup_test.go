package mesh

import (
	"path/filepath"
	"slices"
	"testing"
	"time"

	pb "github.com/ScotMesh/RepeaterTastic/api/meshtastic"
)

func TestStaleAndForget(t *testing.T) {
	h, _, _ := virtualHost(t, Config{Favorites: []uint32{0x105}})
	other, _, _ := virtualHost(t, Config{})
	marks, err := LoadMarks(filepath.Join(t.TempDir(), "marks.json"))
	if err != nil {
		t.Fatal(err)
	}
	h.SetMarks(marks)
	other.SetMarks(marks)
	JoinSite(h, other)
	now := time.Now()
	old, fresh := now.Add(-8*24*time.Hour), now.Add(-6*24*time.Hour)
	add := func(o *Host, num uint32, at time.Time, name string, mqtt bool) {
		if name != "" {
			o.DB.SetUser(num, &pb.User{LongName: name})
		}
		o.DB.Update(num, func(e *NodeEntry) { e.LastHeard, e.ViaMQTT = at, mqtt })
	}
	add(h, 0x101, old, "Old", false)
	add(h, 0x102, old, "Old here, heard on the other radio", false)
	add(other, 0x102, fresh, "Old here, heard on the other radio", false)
	add(h, 0x103, old, "Starred", false)
	add(h, 0x104, old, "Ignored", false)
	add(h, 0x105, old, "Relay favourite", false)
	add(h, 0x106, fresh, "", false)
	add(h, 0x107, fresh, "MQTT", true)
	add(h, 0x108, time.Time{}, "Contact never heard", false)
	yes := true
	if _, err := h.SetMark(0x103, MarkChange{Favorite: &yes}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.SetMark(0x104, MarkChange{Ignored: &yes}); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		set  Cleanup
		want []uint32
	}{
		{Cleanup{}, []uint32{0x101, 0x108}},
		{Cleanup{Days: 5}, []uint32{0x101, 0x102, 0x106, 0x107, 0x108}},
		{Cleanup{NoName: true}, []uint32{0x101, 0x106, 0x108}},
		{Cleanup{MQTTOnly: true}, []uint32{0x101, 0x107, 0x108}},
	} {
		if got := h.Stale(c.set, now); !slices.Equal(got, c.want) {
			t.Errorf("%+v picks %x, want %x", c.set, got, c.want)
		}
	}

	NewCleaner(h, Cleanup{}, quietLog()).once(now) // off
	if _, ok := h.DB.Get(0x101); !ok {
		t.Fatal("cleaned up while off")
	}
	NewCleaner(h, Cleanup{Auto: true}, quietLog()).once(now)
	if _, ok := h.DB.Get(0x101); ok {
		t.Fatal("old node kept")
	}
	if _, ok := h.DB.Get(0x108); !ok {
		t.Fatal("a contact was cleaned up by itself")
	}
	if n, err := h.Forget([]uint32{0x102, 0x103, 0x104, 0x105}); n != 1 || err != nil {
		t.Fatalf("forgot %d, %v", n, err)
	}
	if _, ok := other.DB.Get(0x102); ok {
		t.Fatal("the other radio still lists it")
	}

	again, err := LoadMarks(marks.path)
	if err != nil {
		t.Fatal(err)
	}
	h.SetMarks(again) // as after a restart
	if !h.Forgotten(0x101, uint32(old.Unix())) || h.Forgotten(0x101, uint32(now.Add(time.Minute).Unix())) {
		t.Fatal("a forgotten node should stay away until it is heard again")
	}
	if err := h.Marks().Remember(0x101); err != nil || h.Forgotten(0x101, 0) {
		t.Fatalf("a contact added again is still forgotten: %v", err)
	}
	if (Cleanup{Days: 366}).Validate() == nil || (Cleanup{Days: -1}).Validate() == nil {
		t.Fatal("bad days accepted")
	}
}
