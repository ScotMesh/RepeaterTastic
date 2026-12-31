package nodes

import (
	"testing"
	"time"

	pb "github.com/ScotMesh/RepeaterTastic/api/meshtastic"
	"github.com/ScotMesh/RepeaterTastic/internal/mesh"
	"github.com/ScotMesh/RepeaterTastic/internal/mtclient/mtclienttest"
)

// markCounts counts the mark messages a fake node got, by node.
func markCounts(f *mtclienttest.Node) (star, unstar, ignore, allow, contact map[uint32]int) {
	star, unstar, ignore, allow, contact = map[uint32]int{}, map[uint32]int{}, map[uint32]int{}, map[uint32]int{}, map[uint32]int{}
	for _, m := range f.Admins() {
		switch v := m.PayloadVariant.(type) {
		case *pb.AdminMessage_SetFavoriteNode:
			star[v.SetFavoriteNode]++
		case *pb.AdminMessage_RemoveFavoriteNode:
			unstar[v.RemoveFavoriteNode]++
		case *pb.AdminMessage_SetIgnoredNode:
			ignore[v.SetIgnoredNode]++
		case *pb.AdminMessage_RemoveIgnoredNode:
			allow[v.RemoveIgnoredNode]++
		case *pb.AdminMessage_AddContact:
			contact[v.AddContact.NodeNum]++
		}
	}
	return
}

func TestMarksReachAnIdentity(t *testing.T) {
	const known, stranger = 0x11112222, 0x33334444
	on, off := true, false
	fake := mtclienttest.New(hostedNum)
	fake.Update(func(s *mtclienttest.State) { s.Others = []*pb.NodeInfo{{Num: known}} })
	r := startNode(t, fake, t.TempDir(), 2*time.Second)
	r.id.IsRelay = false
	r.h.DB.SetUser(stranger, &pb.User{Id: "!33334444", LongName: "Stranger", PublicKey: make([]byte, 32)})
	for _, num := range []uint32{known, stranger} {
		if _, err := r.h.SetMark(num, mesh.MarkChange{Favorite: &on}); err != nil {
			t.Fatal(err)
		}
	}
	eventually(t, "both starred, the stranger as a contact first", func() bool {
		star, _, _, _, contact := markCounts(fake)
		return star[known] > 0 && star[stranger] > 0 && contact[stranger] > 0 && contact[known] == 0
	})
	if _, err := r.h.SetMark(known, mesh.MarkChange{Favorite: &off}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "unstarred", func() bool { _, unstar, _, _, _ := markCounts(fake); return unstar[known] > 0 })
}

func TestRelayWithItsOwnRadioIsToldWhomToIgnore(t *testing.T) {
	const num = 0x11112222
	on, off := true, false
	fake := mtclienttest.New(hostedNum)
	r := startNode(t, fake, t.TempDir(), 2*time.Second)
	if _, err := r.h.SetMark(num, mesh.MarkChange{Ignored: &on}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "ignored", func() bool { _, _, ignore, _, _ := markCounts(fake); return ignore[num] > 0 })
	if _, err := r.h.SetMark(num, mesh.MarkChange{Ignored: &off, Favorite: &on}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "allowed again", func() bool { _, _, _, allow, _ := markCounts(fake); return allow[num] > 0 })
	if star, _, _, _, _ := markCounts(fake); len(star) > 0 {
		t.Fatalf("a star became relay priority: %v", star)
	}
}

func TestForgottenNodesLeaveTheNodeAndStayAway(t *testing.T) {
	const gone, kept = 0x11112222, 0x33334444
	fake := mtclienttest.New(hostedNum)
	old := uint32(time.Now().Add(-30 * 24 * time.Hour).Unix())
	fake.Update(func(s *mtclienttest.State) {
		s.Others = []*pb.NodeInfo{{Num: gone, LastHeard: old, User: &pb.User{LongName: "Gone"}}, {Num: kept, LastHeard: old, User: &pb.User{LongName: "Kept"}}}
	})
	r := startNode(t, fake, t.TempDir(), 2*time.Second)
	eventually(t, "both listed", func() bool {
		_, a := r.h.DB.Get(gone)
		_, b := r.h.DB.Get(kept)
		return a && b
	})
	if n, err := r.h.Forget([]uint32{gone}); n != 1 || err != nil {
		t.Fatalf("forgot %d, %v", n, err)
	}
	eventually(t, "removed from the node", func() bool {
		for _, m := range fake.Admins() {
			if m.GetRemoveByNodenum() == kept {
				t.Fatal("removed a node nobody forgot")
			}
			if m.GetRemoveByNodenum() == gone {
				return true
			}
		}
		return false
	})
	r.h.SyncRemote(r.id, remoteState(r.n.client.Snapshot())) // the node may still list it
	r.h.SyncRemote(r.id, mesh.RemoteState{NodeNum: hostedNum, User: &pb.User{}, Nodes: []*pb.NodeInfo{{Num: gone, LastHeard: old}}})
	if _, ok := r.h.DB.Get(gone); ok {
		t.Fatal("the node brought it back")
	}
}
