package web

import (
	"net/http"
	"time"

	"github.com/ScotMesh/RepeaterTastic/internal/mesh"
	"github.com/ScotMesh/RepeaterTastic/internal/wire"
)

// getCleanup is GET /nodes/cleanup: the clean-up's settings and the nodes it would remove now.
func (s *Server) getCleanup(w http.ResponseWriter, r *http.Request) {
	c := s.opt.Cleaner.Settings()
	stale := map[uint32]bool{}
	for _, num := range s.opt.Host.Stale(c, time.Now()) {
		stale[num] = true
	}
	list := []map[string]any{}
	for _, n := range s.siteNodes(s.radios) {
		if num, _ := n["node_num"].(uint32); stale[num] {
			list = append(list, n)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"settings": c, "nodes": list})
}

// putCleanup is PUT /nodes/cleanup: save the settings, then answer like GET.
func (s *Server) putCleanup(w http.ResponseWriter, r *http.Request) {
	var c mesh.Cleanup
	if !readJSON(w, r, &c) {
		return
	}
	if err := c.Validate(); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.cfgMu.Lock()
	was := s.cfg.Cleanup
	s.cfg.Cleanup = c
	s.cfgMu.Unlock()
	if was.WithDefaults() != c.WithDefaults() {
		if err := s.saveIfPath(); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	s.opt.Cleaner.Set(c)
	s.getCleanup(w, r)
}

// forgetNodes is POST /nodes/forget: remove these nodes from every radio and identity.
func (s *Server) forgetNodes(w http.ResponseWriter, r *http.Request) {
	var req struct {
		NodeIDs []string `json:"node_ids"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	nums := make([]uint32, 0, len(req.NodeIDs))
	for _, id := range req.NodeIDs {
		num, err := wire.ParseNodeID(id)
		if err != nil {
			writeError(w, http.StatusBadRequest, "bad node id "+id)
			return
		}
		nums = append(nums, num)
	}
	n, err := s.opt.Host.Forget(nums)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "not saved: "+err.Error())
		return
	}
	s.log.Info("nodes cleaned up", "removed", n, "kept", len(nums)-n)
	writeJSON(w, http.StatusOK, map[string]any{"removed": n, "kept": len(nums) - n})
}
