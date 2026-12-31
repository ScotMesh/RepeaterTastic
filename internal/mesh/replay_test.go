package mesh

import (
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	pb "github.com/ScotMesh/RepeaterTastic/api/meshtastic"
)

// meshtasticd resends old positions and telemetry on every connect: they aren't news.
func TestReplayedPacketsKeepTheirTime(t *testing.T) {
	h, id, _ := remoteHost(t)
	const known, unknown = 0x0badcafe, 0x0badbeef
	old := time.Now().Add(-48 * time.Hour).Truncate(time.Second)
	telemetry := func(from uint32, at time.Time, battery uint32) *pb.MeshPacket {
		b, _ := proto.Marshal(&pb.Telemetry{Variant: &pb.Telemetry_DeviceMetrics{DeviceMetrics: &pb.DeviceMetrics{BatteryLevel: &battery}}})
		return &pb.MeshPacket{From: from, To: 0xffffffff, Id: battery, RxTime: proto.Uint32(uint32(at.Unix())), PayloadVariant: &pb.MeshPacket_Decoded{
			Decoded: &pb.Data{Portnum: pb.PortNum_TELEMETRY_APP, Payload: b}}}
	}
	h.DB.Update(known, func(e *NodeEntry) { e.LastHeard = time.Now() })
	before, _ := h.DB.Get(known)
	rx := h.Counters.Rx.Load()
	h.RemoteReceived(id, telemetry(known, old, 10))
	h.RemoteReceived(id, telemetry(unknown, old, 20))
	if e, _ := h.DB.Get(known); !e.LastHeard.Equal(before.LastHeard) || e.Metrics.GetBatteryLevel() == 10 {
		t.Fatalf("history overwrote a node heard since: %v, %v", e.LastHeard, e.Metrics)
	}
	if e, _ := h.DB.Get(unknown); !e.LastHeard.Equal(old) || e.Metrics.GetBatteryLevel() != 20 {
		t.Fatalf("history of an unheard node: %v, %v", e.LastHeard, e.Metrics)
	}
	if n := h.Counters.Rx.Load(); n != rx {
		t.Fatalf("history counted as %d received packets", n-rx)
	}

	live := telemetry(unknown, time.Now(), 30)
	h.RemoteReceived(id, live)
	if e, _ := h.DB.Get(unknown); time.Since(e.LastHeard) > time.Minute || e.Metrics.GetBatteryLevel() != 30 {
		t.Fatalf("a live packet: %v, %v", e.LastHeard, e.Metrics)
	}
}
