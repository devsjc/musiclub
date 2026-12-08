package web

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"musiclub/internal/store"
)

func TestAudioOnTheVotingPage(t *testing.T) {
	e := newEnv(t)
	c, sam, _, _, subs := votingClub(t, e, "friends")
	otherClub, otherSam, _, _, _ := votingClub(t, e, "others")
	m4a := "\x00\x00\x00\x1cftypM4A song"
	require.NoError(t, store.NewAudio(e.db).Save(context.Background(),
		store.WantedAudio{SubmissionID: subs[0].ID, URL: subs[0].URL}, []byte(m4a)))
	path := func(club string, i int) string {
		return fmt.Sprintf("/c/%s/rounds/2026-03/songs/%d/audio", club, subs[i].ID)
	}

	body := e.do("GET", "/c/friends/rounds/2026-03", &sam, c, nil).Body.String()
	require.Equal(t, 1, strings.Count(body, `<a class="key play"`), "only the song with audio")
	require.Contains(t, body, `href="`+path("friends", 0)+`"`)
	require.Contains(t, body, "</html>", "rendered fully")

	rec := e.do("GET", path("friends", 0), &sam, c, nil)
	wantStatus(t, rec, http.StatusOK)
	require.Equal(t, m4a, rec.Body.String())
	require.Equal(t, "audio/mp4", rec.Header().Get("Content-Type"))

	req := httptest.NewRequest("GET", path("friends", 0), nil)
	req.Header.Set("Range", "bytes=4-7")
	rec = httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	wantStatus(t, rec, http.StatusPartialContent)
	require.Equal(t, "ftyp", rec.Body.String())

	wantStatus(t, e.do("GET", path("friends", 1), &sam, c, nil), http.StatusNotFound)
	wantStatus(t, e.do("GET", path("others", 0), &otherSam, otherClub, nil), http.StatusNotFound)
}

func TestAudioType(t *testing.T) {
	require.Equal(t, "audio/webm", audioType([]byte("\x1a\x45\xdf\xa3 song")))
	require.Equal(t, "audio/mp4", audioType([]byte("\x00\x00\x00\x1cftypM4A song")))
	require.Equal(t, "audio/mpeg", audioType([]byte("ID3 song")))
}
