package api

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"

	"taskmaster/internal/store"
)

// ---------- backups ----------

func (s *Server) handleListBackups(w http.ResponseWriter, r *http.Request) {
	backups, err := s.st.ListBackups(r.Context())
	if err != nil {
		internalError(w, err)
		return
	}
	if backups == nil {
		backups = []store.BackupInfo{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"backups": backups})
}

func (s *Server) handleCreateBackup(w http.ResponseWriter, r *http.Request) {
	backup, err := s.st.CreateBackup(r.Context())
	if err != nil {
		internalError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"backup": backup})
}

func (s *Server) handleDownloadBackup(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	path, err := s.st.BackupPath(name)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "not found")
			return
		}
		respondError(w, err)
		return
	}
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			writeError(w, http.StatusNotFound, "not found")
			return
		}
		internalError(w, err)
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		internalError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", `attachment; filename="`+filepath.Base(name)+`"`)
	http.ServeContent(w, r, name, info.ModTime(), f)
}

// ---------- undo ----------

func (s *Server) handleUndo(w http.ResponseWriter, r *http.Request) {
	result, err := s.st.Undo(r.Context())
	if err != nil {
		if errors.Is(err, store.ErrNothingToUndo) {
			writeError(w, http.StatusConflict, "nothing to undo")
			return
		}
		respondError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "undone": result})
}

// ---------- export / import ----------

func (s *Server) handleExport(w http.ResponseWriter, r *http.Request) {
	data, err := s.st.Export(r.Context(), Version)
	if err != nil {
		internalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, data)
}

func (s *Server) handleImport(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Confirm bool         `json:"confirm"`
		Mode    string       `json:"mode"`
		Data    store.Export `json:"data"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if !body.Confirm {
		writeError(w, http.StatusBadRequest, "import requires confirm:true")
		return
	}
	counts, err := s.st.Import(r.Context(), body.Data, body.Mode)
	if err != nil {
		respondError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "imported": counts})
}

// ---------- ranking tie-break ----------

func (s *Server) handleGetRanking(w http.ResponseWriter, r *http.Request) {
	ranking, err := s.st.GetRankingSettings(r.Context())
	if err != nil {
		internalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, ranking)
}

func (s *Server) handleUpdateRanking(w http.ResponseWriter, r *http.Request) {
	var body struct {
		TieBreak string `json:"tieBreak"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	ranking, err := s.st.SetRankingTieBreak(r.Context(), body.TieBreak)
	if err != nil {
		respondError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, ranking)
}
