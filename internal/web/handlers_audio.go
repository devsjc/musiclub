package web

import (
	"errors"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strconv"

	"musiclub/internal/domain"
	"musiclub/internal/store"
)

// handleSubmissionAudio streams a song's downloaded audio, if the round may play
// it now (the database's playable view). Everything else is a plain 404, so the
// response never says whether a song exists. The URL carries only ids already on
// the voting page, never who submitted the song.
func (s *Server) handleSubmissionAudio(w http.ResponseWriter, r *http.Request, round domain.Round) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64) // 0 isn't any song
	if s.audioDir == "" {
		http.NotFound(w, r)
		return
	}
	name, err := s.media.PlayableFile(r.Context(), round.ClubID, round.ID, id)
	if errors.Is(err, store.ErrNotFound) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		s.serverError(w, r, err)
		return
	}

	f, err := os.Open(filepath.Join(s.audioDir, filepath.Base(name)))
	if errors.Is(err, os.ErrNotExist) {
		slog.Warn("audio file is missing; an admin can queue the download again", "submission", id, "file", name)
		http.NotFound(w, r)
		return
	}
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		s.serverError(w, r, err)
		return
	}

	w.Header().Set("Content-Type", "audio/mp4")
	w.Header().Set("Cache-Control", "private, no-cache")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, r, "", info.ModTime(), f) // handles Range, so players can seek
}

// handleAdminRetryAudio queues the round's failed downloads again.
func (s *Server) handleAdminRetryAudio(w http.ResponseWriter, r *http.Request, round domain.Round) {
	if s.audioDir == "" {
		s.fail(w, r, http.StatusNotFound, "Audio downloads are not enabled.")
		return
	}
	s.finishAdmin(w, r, s.media.RetryFailed(r.Context(), round.ClubID, round.ID), retryAudioRefusals)
}

// handleAdminRetrySongAudio queues one song's download again, from the review page.
func (s *Server) handleAdminRetrySongAudio(w http.ResponseWriter, r *http.Request, round domain.Round) {
	if s.audioDir == "" {
		s.fail(w, r, http.StatusNotFound, "Audio downloads are not enabled.")
		return
	}
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64) // 0 isn't any song
	err := s.media.Retry(r.Context(), round.ClubID, round.ID, id)
	s.finish(w, r, err, "/admin/rounds/"+round.Month+"/review", retryAudioRefusals, func(status int, msg string) {
		s.fail(w, r, status, msg)
	})
}
