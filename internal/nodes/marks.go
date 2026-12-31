package nodes

import (
	"context"
	"time"

	"google.golang.org/protobuf/proto"

	pb "github.com/ScotMesh/RepeaterTastic/api/meshtastic"
	"github.com/ScotMesh/RepeaterTastic/internal/mesh"
	"github.com/ScotMesh/RepeaterTastic/internal/mtclient"
)

// markTimeout is how long a node gets to take one changed mark.
const markTimeout = 30 * time.Second

// MarkChanged gives the node a mark the operator has just changed. A node that isn't answering
// gets it when it next connects.
func (n *Node) MarkChanged(num uint32) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), markTimeout)
		defer cancel()
		n.sendMarks(ctx, func(h *mesh.Host, id *mesh.Identity, s mtclient.Snapshot) []*pb.AdminMessage {
			return markMsgs(h, id, s, num, true)
		})
	}()
}

// syncMarks gives the node every mark it lacks.
func (n *Node) syncMarks(ctx context.Context) {
	n.sendMarks(ctx, func(h *mesh.Host, id *mesh.Identity, s mtclient.Snapshot) []*pb.AdminMessage {
		var msgs []*pb.AdminMessage
		marks := h.Marks().All()
		for num := range marks {
			msgs = append(msgs, markMsgs(h, id, s, num, false)...)
		}
		for num := range s.Nodes {
			if _, marked := marks[num]; !marked {
				msgs = append(msgs, markMsgs(h, id, s, num, false)...)
			}
		}
		return msgs
	})
}

func (n *Node) sendMarks(ctx context.Context, build func(*mesh.Host, *mesh.Identity, mtclient.Snapshot) []*pb.AdminMessage) {
	n.editMu.Lock()
	defer n.editMu.Unlock()
	n.mu.Lock()
	h, id := n.host, n.id
	n.mu.Unlock()
	s := n.client.Snapshot()
	if h == nil || id == nil || !s.Connected || !n.seeded(s) {
		return
	}
	for _, m := range build(h, id, s) {
		if _, err := n.client.Admin(ctx, m); err != nil {
			n.logf("meshtasticd: node %s didn't take a %s: %v; it is sent again on the next connection", id.NodeID(), settingName(m), err)
			return
		}
	}
}

// markMsgs brings one node's marks on a meshtasticd in line with the site's. Identities take the
// stars, so meshtasticd never drops a starred node's key. A relay doesn't: its favourites are its
// relay priorities. Only a node with its own radio is told whom to ignore, as the host keeps
// ignored traffic from the others. changed means the mark was just set, so what the node last
// reported may be out of date.
func markMsgs(h *mesh.Host, id *mesh.Identity, s mtclient.Snapshot, num uint32, changed bool) []*pb.AdminMessage {
	if num == 0 || num == s.NodeNum() {
		return nil
	}
	k, info := h.Marks().Get(num), s.Nodes[num]
	var msgs []*pb.AdminMessage
	switch own := !id.Hosted(); {
	case own && k.Ignored && (changed || !info.GetIsIgnored()):
		msgs = append(msgs, &pb.AdminMessage{PayloadVariant: &pb.AdminMessage_SetIgnoredNode{SetIgnoredNode: num}})
	case !k.Ignored && (changed || info.GetIsIgnored()):
		msgs = append(msgs, &pb.AdminMessage{PayloadVariant: &pb.AdminMessage_RemoveIgnoredNode{RemoveIgnoredNode: num}})
	}
	if id.IsRelay {
		return msgs
	}
	switch {
	case k.Favorite && (changed || !info.GetIsFavorite()):
		if info == nil { // a node can't star a stranger
			e, ok := h.DB.Get(num)
			if !ok || e.User == nil {
				return msgs
			}
			msgs = append(msgs, &pb.AdminMessage{PayloadVariant: &pb.AdminMessage_AddContact{
				AddContact: &pb.SharedContact{NodeNum: num, User: proto.Clone(e.User).(*pb.User)}}})
		}
		msgs = append(msgs, &pb.AdminMessage{PayloadVariant: &pb.AdminMessage_SetFavoriteNode{SetFavoriteNode: num}})
	case !k.Favorite && changed:
		// Only when just unstarred: meshtasticd also favourites the contacts an app adds, to keep them.
		msgs = append(msgs, &pb.AdminMessage{PayloadVariant: &pb.AdminMessage_RemoveFavoriteNode{RemoveFavoriteNode: num}})
	}
	return msgs
}
