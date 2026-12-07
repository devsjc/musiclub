package web

import (
	"bytes"
	"errors"
	"net/http"
	"strconv"
	"time"

	"musiclub/internal/domain"
	"musiclub/internal/store"
)

// handleAudio plays a song, if the round allows it now.
func (s *Server) handleAudio(w http.ResponseWriter, r *http.Request, round domain.Round) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64) // 0 isn't any song
	data, err := s.audio.Get(r.Context(), round.ID, id)
	if errors.Is(err, store.ErrNotFound) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	w.Header().Set("Content-Type", audioType(data))
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(data)) // supports seeking
}

// audioType tells apart the formats we download.
func audioType(data []byte) string {
	switch {
	case bytes.HasPrefix(data, []byte("\x1a\x45\xdf\xa3")):
		return "audio/webm"
	case len(data) > 8 && string(data[4:8]) == "ftyp":
		return "audio/mp4"
	}
	return "audio/mpeg"
}
