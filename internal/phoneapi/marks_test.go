package phoneapi

import (
	"testing"
	"time"

	pb "github.com/ScotMesh/RepeaterTastic/api/meshtastic"
	"github.com/ScotMesh/RepeaterTastic/internal/mesh"
)

func TestAppMarksGoOnTheSiteList(t *testing.T) {
	const num = 0x11112222
	h, id, _ := testServer(t)
	s, _ := newTestSession(t, h, id)
	for i, step := range []struct {
		m    *pb.AdminMessage
		want mesh.Mark
	}{
		{&pb.AdminMessage{PayloadVariant: &pb.AdminMessage_SetFavoriteNode{SetFavoriteNode: num}}, mesh.Mark{Favorite: true}},
		{&pb.AdminMessage{PayloadVariant: &pb.AdminMessage_ToggleMutedNode{ToggleMutedNode: num}}, mesh.Mark{Favorite: true, Muted: true}},
		{&pb.AdminMessage{PayloadVariant: &pb.AdminMessage_ToggleMutedNode{ToggleMutedNode: num}}, mesh.Mark{Favorite: true}},
		{&pb.AdminMessage{PayloadVariant: &pb.AdminMessage_RemoveFavoriteNode{RemoveFavoriteNode: num}}, mesh.Mark{}},
		{&pb.AdminMessage{PayloadVariant: &pb.AdminMessage_SetIgnoredNode{SetIgnoredNode: num}}, mesh.Mark{Ignored: true}},
		{&pb.AdminMessage{PayloadVariant: &pb.AdminMessage_RemoveIgnoredNode{RemoveIgnoredNode: num}}, mesh.Mark{}},
		// Apps add a contact before every DM: that alone is no star.
		{&pb.AdminMessage{PayloadVariant: &pb.AdminMessage_AddContact{AddContact: &pb.SharedContact{NodeNum: num}}}, mesh.Mark{}},
		{&pb.AdminMessage{PayloadVariant: &pb.AdminMessage_AddContact{AddContact: &pb.SharedContact{NodeNum: num, ShouldIgnore: true}}}, mesh.Mark{Ignored: true}},
	} {
		s.HandleToRadio(adminToSelf(id, uint32(500+i), step.m))
		if got := h.Marks().Get(num); got != step.want {
			t.Fatalf("after %s: %+v, want %+v", adminKind(step.m), got, step.want)
		}
	}
}

func TestAppRemovesANodeFromTheSite(t *testing.T) {
	const num = 0x11112222
	h, id, _ := testServer(t)
	h.DB.Update(num, func(e *mesh.NodeEntry) { e.LastHeard = time.Now() })
	s, _ := newTestSession(t, h, id)
	s.HandleToRadio(adminToSelf(id, 600, &pb.AdminMessage{PayloadVariant: &pb.AdminMessage_RemoveByNodenum{RemoveByNodenum: num}}))
	if _, ok := h.DB.Get(num); ok || !h.Forgotten(num, 0) {
		t.Fatal("still listed")
	}
	s.HandleToRadio(adminToSelf(id, 601, &pb.AdminMessage{PayloadVariant: &pb.AdminMessage_AddContact{AddContact: &pb.SharedContact{NodeNum: num}}}))
	if h.Forgotten(num, 0) {
		t.Fatal("a contact added again is still forgotten")
	}
}
