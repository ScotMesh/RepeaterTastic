package phoneapi

import (
	"google.golang.org/protobuf/proto"

	pb "github.com/ScotMesh/RepeaterTastic/api/meshtastic"
	"github.com/ScotMesh/RepeaterTastic/internal/mesh"
)

// noteMark puts a star, ignore, mute or removal an app gives its own node on the site's list, so it
// holds for every identity. The node still gets the message and answers it.
func (s *Session) noteMark(p *pb.MeshPacket) {
	if p.GetDecoded().GetPortnum() != pb.PortNum_ADMIN_APP {
		return
	}
	var m pb.AdminMessage
	if proto.Unmarshal(p.GetDecoded().GetPayload(), &m) != nil {
		return
	}
	if num := m.GetRemoveByNodenum(); num != 0 {
		if _, err := s.host.Forget([]uint32{num}); err != nil {
			s.log.Info("node removed in an app not forgotten", "identity", s.id.NodeID(), "err", err)
		}
		return
	}
	if c := m.GetAddContact(); c != nil {
		_ = s.host.Marks().Remember(c.GetNodeNum())
	}
	num, change := s.markIn(&m)
	if num == 0 || num == s.id.NodeNum {
		return
	}
	if _, err := s.host.SetMark(num, change); err != nil {
		s.log.Info("mark from an app not kept", "identity", s.id.NodeID(), "err", err)
	}
}

// markIn is the node an admin message marks and how, or 0 when it marks none.
func (s *Session) markIn(m *pb.AdminMessage) (uint32, mesh.MarkChange) {
	on, off := true, false
	switch v := m.PayloadVariant.(type) {
	case *pb.AdminMessage_SetFavoriteNode:
		return v.SetFavoriteNode, mesh.MarkChange{Favorite: &on}
	case *pb.AdminMessage_RemoveFavoriteNode:
		return v.RemoveFavoriteNode, mesh.MarkChange{Favorite: &off}
	case *pb.AdminMessage_SetIgnoredNode:
		return v.SetIgnoredNode, mesh.MarkChange{Ignored: &on}
	case *pb.AdminMessage_RemoveIgnoredNode:
		return v.RemoveIgnoredNode, mesh.MarkChange{Ignored: &off}
	case *pb.AdminMessage_ToggleMutedNode:
		muted := !s.host.Marks().Get(v.ToggleMutedNode).Muted
		return v.ToggleMutedNode, mesh.MarkChange{Muted: &muted}
	case *pb.AdminMessage_AddContact:
		if v.AddContact.GetShouldIgnore() {
			return v.AddContact.GetNodeNum(), mesh.MarkChange{Ignored: &on}
		}
	}
	return 0, mesh.MarkChange{}
}
