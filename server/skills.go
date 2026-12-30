package server

import (
	"net/http"
	"strings"
)

func (s *Server) handleListSkills(w http.ResponseWriter, r *http.Request) {
	list, err := s.solver.ListSkills()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "list skills failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"skills": list, "skills_dir": s.cfg.SkillsDir})
}

func (s *Server) handleGetSkill(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimSpace(r.PathValue("name"))
	skill, err := s.solver.ReadSkill(name)
	if err != nil {
		mapError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"skill": skill})
}

func (s *Server) handlePutSkill(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimSpace(r.PathValue("name"))
	var req struct {
		Content string `json:"content"`
	}
	if err := decodeJSON(w, r, s.cfg.MaxBodyBytes, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	skill, err := s.solver.SaveSkill(r.Context(), authSubject, name, req.Content)
	if err != nil {
		mapError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"skill": skill})
}
