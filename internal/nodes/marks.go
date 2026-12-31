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

// forgetTimeout is how long a node gets to remove old nodes: each one makes it save its list.
const forgetTimeout = 10 * time.Minute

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

// NodesForgotten clears the node's list of what the site has forgotten.
func (n *Node) NodesForgotten() {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), forgetTimeout)
		defer cancel()
		n.syncForgotten(ctx)
	}()
}

// syncForgotten removes the nodes the site has forgotten one at a time: meshtasticd's own reset
// would restart it and drop the ignored nodes too. Settings changes may slip in between.
func (n *Node) syncForgotten(ctx context.Context) {
	n.mu.Lock()
	h, id := n.host, n.id
	n.mu.Unlock()
	s := n.client.Snapshot()
	if h == nil || id == nil || !s.Connected || !n.seeded(s) {
		return
	}
	for num, info := range s.Nodes {
		if num == s.NodeNum() || !h.Forgotten(num, info.GetLastHeard()) {
			continue
		}
		n.editMu.Lock()
		_, err := n.client.Admin(ctx, &pb.AdminMessage{PayloadVariant: &pb.AdminMessage_RemoveByNodenum{RemoveByNodenum: num}})
		n.editMu.Unlock()
		if err != nil {
			n.logf("meshtasticd: node %s didn't remove an old node: %v; the rest go on the next connection", id.NodeID(), err)
			return
		}
		n.client.DropNode(num)
	}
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
