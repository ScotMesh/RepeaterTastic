package mesh

import (
	"os"
	"path/filepath"
	"testing"

	pb "github.com/ScotMesh/RepeaterTastic/api/meshtastic"
	"github.com/ScotMesh/RepeaterTastic/internal/wire"
)

func ptr[T any](v T) *T { return &v }

func TestMarksKeepAndExclude(t *testing.T) {
	path := filepath.Join(t.TempDir(), "marks.json")
	m, err := LoadMarks(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []MarkChange{{Favorite: ptr(true), Muted: ptr(true)}, {Ignored: ptr(true)}} {
		if _, err := m.set(0xabcd, c); err != nil {
			t.Fatal(err)
		}
	}
	want := Mark{Ignored: true, Muted: true} // ignoring took the star off
	m, err = LoadMarks(path)
	if err != nil || m.Get(0xabcd) != want {
		t.Fatalf("read back %+v, %v", m.Get(0xabcd), err)
	}
	if _, err := m.set(0xabcd, MarkChange{Ignored: ptr(false), Muted: ptr(false)}); err != nil || len(m.All()) != 0 {
		t.Fatalf("cleared: %v, %v", m.All(), err)
	}
}

func TestDamagedMarksAreNotOverwritten(t *testing.T) {
	path := filepath.Join(t.TempDir(), "marks.json")
	if err := os.WriteFile(path, []byte("{oops"), 0o600); err != nil {
		t.Fatal(err)
	}
	m, err := LoadMarks(path)
	if err == nil {
		t.Fatal("damaged file read")
	}
	if _, err := m.set(5, MarkChange{Favorite: ptr(true)}); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(path); string(b) != "{oops" {
		t.Fatalf("file is now %q", b)
	}
}

func TestMarksAdoptOnce(t *testing.T) {
	none := func(uint32) bool { return false }
	m := NewMarks()
	held := []*pb.NodeInfo{{Num: 10, IsFavorite: true}, {Num: 11, IsIgnored: true}, {Num: 12, IsFavorite: true}}
	_ = m.adopt(1, false, held, func(n uint32) bool { return n == 12 })
	if !m.Get(10).Favorite || !m.Get(11).Ignored || m.Get(12) != (Mark{}) {
		t.Fatalf("adopted %v", m.All())
	}
	if _, err := m.set(10, MarkChange{Favorite: ptr(false)}); err != nil {
		t.Fatal(err)
	}
	_ = m.adopt(1, false, held, none) // a reconnect doesn't bring the star back
	_ = m.adopt(2, true, held, none)  // nor do a relay's priorities
	if m.Get(10).Favorite || m.Get(12).Favorite {
		t.Fatalf("after reconnect %v", m.All())
	}
}

func TestSetMarkRefusesOwnAndBadNodes(t *testing.T) {
	h, _, _ := virtualHost(t, Config{})
	id, _ := NewIdentity(nil, "Own", "OWN")
	if err := h.AddIdentity(id); err != nil {
		t.Fatal(err)
	}
	for _, num := range []uint32{0, 0xffffffff, id.NodeNum} {
		if _, err := h.SetMark(num, MarkChange{Ignored: ptr(true)}); err == nil {
			t.Errorf("%08x marked", num)
		}
	}
	if _, err := h.SetMark(0xabcd, MarkChange{Ignored: ptr(true)}); err != nil {
		t.Fatal(err)
	}
	if e, ok := h.DB.Get(0xabcd); !ok || !e.Ignored || !h.Ignored(0xabcd) {
		t.Fatalf("a node not heard yet isn't listed: %+v %v", e, ok)
	}
}

func TestMutedMessagesAreNotUnread(t *testing.T) {
	h, _, _ := virtualHost(t, Config{})
	h.Messages.Add(1, &Message{ID: 1, From: "!0000abcd", To: "!00000001", Direction: "in", Time: 5})
	if n := h.Messages.UnreadTotal(1, "!00000001"); n != 1 {
		t.Fatalf("unread %d", n)
	}
	if _, err := h.SetMark(0xabcd, MarkChange{Muted: ptr(true)}); err != nil {
		t.Fatal(err)
	}
	if n := h.Messages.UnreadTotal(1, "!00000001"); n != 0 {
		t.Fatalf("muted unread %d", n)
	}
}

func TestIgnoredPacketsStopAtTheLog(t *testing.T) {
	h, _, relay := virtualHost(t, Config{})
	tap, link := &recordingTap{}, &chanLink{}
	h.AddAirTap(tap)
	h.AddLink(link)
	if _, err := h.SetMark(stranger, MarkChange{Ignored: ptr(true)}); err != nil {
		t.Fatal(err)
	}
	p := onChannel(t, h, relay, 0, hdr{stranger, wire.Broadcast, 71}, textData("spam"))
	h.HandleReceived(p, nil) // from a link
	if _, _, n := tap.counts(); n != 0 || len(link.heard) != 0 {
		t.Fatalf("an ignored packet went on: taps %d, links %v", n, link.heard)
	}
	if recs := h.Packets.List(1, 0, nil); len(recs) != 1 || recs[0].Kind != "ignored" {
		t.Fatalf("logged %+v", recs)
	}
	if _, err := h.SetMark(stranger, MarkChange{Ignored: ptr(false)}); err != nil {
		t.Fatal(err)
	}
	h.HandleReceived(onChannel(t, h, relay, 0, hdr{stranger, wire.Broadcast, 72}, textData("hello")), nil)
	if _, _, n := tap.counts(); n != 1 || len(link.heard) != 1 {
		t.Fatalf("allowed again: taps %d, links %v", n, link.heard)
	}
}
