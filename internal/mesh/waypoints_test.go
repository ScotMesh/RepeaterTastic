package mesh

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	pb "github.com/ScotMesh/RepeaterTastic/api/meshtastic"
	"github.com/ScotMesh/RepeaterTastic/internal/wire"
)

func TestWaypoints(t *testing.T) {
	h, _, relay := virtualHost(t, Config{})
	n := uint32(100)
	hear := func(from uint32, w *pb.Waypoint) {
		n++
		b, _ := proto.Marshal(w)
		h.HandleReceived(onChannel(t, h, relay, 0, hdr{from, wire.Broadcast, n}, &pb.Data{Portnum: pb.PortNum_WAYPOINT_APP, Payload: b}), nil)
	}
	lat, lon := proto.Int32(559500000), proto.Int32(-31900000)
	hear(stranger, &pb.Waypoint{Id: 1, Name: "Cairn", Icon: 0x2615, LatitudeI: lat, LongitudeI: lon, LockedTo: stranger})
	hear(stranger, &pb.Waypoint{Id: 2, Name: "Nowhere"})
	hear(0x999, &pb.Waypoint{Id: 1, Name: "Hijacked", LatitudeI: lat, LongitudeI: lon, LockedTo: stranger})
	hear(0x999, &pb.Waypoint{Id: 1, Name: "Unlocked by another", LatitudeI: lat, LongitudeI: lon})
	list := h.Waypoints.List(time.Now())
	if len(list) != 1 || list[0].Name != "Cairn" || list[0].Icon != "☕" || list[0].Lat != 55.95 {
		t.Fatalf("waypoints %+v", list)
	}
	path := filepath.Join(t.TempDir(), waypointsFile)
	var again Waypoints
	if err := errors.Join(h.Waypoints.Save(path), again.Load(path)); err != nil || len(again.List(time.Now())) != 1 {
		t.Fatalf("read back %v, %v", again.list, err)
	}
	hear(stranger, &pb.Waypoint{Id: 1, Expire: 1, LockedTo: stranger}) // how apps delete one
	if list := h.Waypoints.List(time.Now()); len(list) != 0 {
		t.Fatalf("deleted waypoint still listed: %+v", list)
	}
}

func TestNeighborsAreKept(t *testing.T) {
	h, _, relay := virtualHost(t, Config{})
	b, _ := proto.Marshal(&pb.NeighborInfo{NodeId: stranger, Neighbors: []*pb.Neighbor{{NodeId: 0x55, Snr: 4.5}, {}}})
	h.HandleReceived(onChannel(t, h, relay, 0, hdr{stranger, wire.Broadcast, 200}, &pb.Data{Portnum: pb.PortNum_NEIGHBORINFO_APP, Payload: b}), nil)
	path := filepath.Join(t.TempDir(), nodeDBFile)
	db := NewNodeDB()
	if err := errors.Join(h.DB.Save(path), db.Load(path)); err != nil {
		t.Fatal(err)
	}
	e, _ := db.Get(stranger)
	if len(e.Neighbors) != 1 || e.Neighbors[0] != (Neighbor{Num: 0x55, SNR: 4.5}) || e.NeighborsAt.IsZero() {
		t.Fatalf("neighbours %+v at %v", e.Neighbors, e.NeighborsAt)
	}
}

func TestRepliesReactionsAndRequests(t *testing.T) {
	h, id, _ := remoteHost(t)
	r := id.Remote().(*fakeRemote)
	pid, err := h.SendReply(id, 0x0badcafe, 0, "👍", true, 77, true)
	if err != nil {
		t.Fatal(err)
	}
	d := r.sent[len(r.sent)-1].GetDecoded()
	if d.ReplyId != 77 || d.Emoji != 1 || string(d.Payload) != "👍" {
		t.Fatalf("sent %v", d)
	}
	if m := h.Messages.List(id.NodeNum, id.NodeID(), "", 0, 1)[0]; m.ID != pid || m.ReplyTo != 77 || !m.Reaction {
		t.Fatalf("stored %+v", m)
	}
	if _, err := h.SendReply(id, 0x0badcafe, 0, "👍", true, 0, true); err == nil {
		t.Fatal("a reaction to nothing was sent")
	}
	h.RemoteReceived(id, &pb.MeshPacket{From: 0x0badcafe, To: id.NodeNum, Id: 5, PayloadVariant: &pb.MeshPacket_Decoded{
		Decoded: &pb.Data{Portnum: pb.PortNum_TEXT_MESSAGE_APP, Payload: []byte("❤️"), ReplyId: pid, Emoji: 1}}})
	if n := h.Messages.UnreadTotal(id.NodeNum, id.NodeID()); n != 0 {
		t.Fatalf("a reaction counts as unread: %d", n)
	}

	if err := h.Request(id, 0x0badcafe, pb.PortNum_TELEMETRY_APP); !errors.Is(err, ErrNoKey) {
		t.Fatalf("telemetry without a key: %v", err)
	}
	h.DB.SetUser(0x0badcafe, &pb.User{LongName: "Neighbour", PublicKey: make([]byte, 32)})
	if err := h.Request(id, 0x0badcafe, pb.PortNum_TELEMETRY_APP); err != nil {
		t.Fatal(err)
	}
	d = r.sent[len(r.sent)-1].GetDecoded()
	ask := &pb.Telemetry{}
	if proto.Unmarshal(d.Payload, ask) != nil || !d.WantResponse || ask.GetDeviceMetrics() == nil {
		t.Fatalf("asked %v", d)
	}
	var re *RoutingError
	if err := h.Request(id, 0x0badcafe, pb.PortNum_POSITION_APP); !errors.As(err, &re) || re.Reason != pb.Routing_RATE_LIMIT_EXCEEDED {
		t.Fatalf("a second request straight away: %v", err)
	}
}
