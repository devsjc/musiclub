package media

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"musiclub/internal/db"
	"musiclub/internal/domain"
	"musiclub/internal/store"
)

type env struct {
	db      *sql.DB
	media   *store.Media
	subs    *store.Submissions
	rounds  *store.Rounds
	club    domain.Club
	round   domain.Round
	players []domain.Player
	dir     string
	w       *Worker
	now     time.Time // the worker's clock
	next    int       // next player to submit
}

func newEnv(t *testing.T, nPlayers int) *env {
	t.Helper()
	d, err := db.Open(":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { d.Close() })

	ctx := context.Background()
	club, err := store.NewClubs(d).Create(ctx, "friends", "Friends")
	require.NoError(t, err)
	e := &env{
		db: d, media: store.NewMedia(d), subs: store.NewSubmissions(d), club: club,
		now: time.Date(2026, 3, 1, 9, 0, 0, 0, time.UTC),
	}
	for _, name := range []string{"sam", "kit", "pat", "lou"}[:nPlayers] {
		p, err := store.NewPlayers(d).Create(ctx, club.ID, name, false)
		require.NoError(t, err)
		e.players = append(e.players, p)
	}

	e.rounds = store.NewRounds(d)
	r, err := e.rounds.Create(ctx, club.ID, "2026-03", e.now, func(ids []int64) int64 { return ids[0] })
	require.NoError(t, err)
	require.NoError(t, e.rounds.SetTheme(ctx, club.ID, r.ID, r.PickerID, "Rain", e.now))
	e.round, err = e.rounds.Get(ctx, club.ID, r.ID)
	require.NoError(t, err)

	e.dir = t.TempDir()
	require.NoError(t, Prepare(e.dir))
	yt := newFake(t)
	yt.Timeout = 10 * time.Second
	e.w = NewWorker(e.media, yt, e.dir)
	e.w.Now = func() time.Time { return e.now }
	return e
}

// add submits a song by the next player whose link is a YouTube watch page with
// the given 11-character id; the fake yt-dlp acts on that id.
func (e *env) add(t *testing.T, id string) domain.Submission {
	t.Helper()
	return e.addURL(t, watch(id), "youtube_music")
}

func (e *env) addURL(t *testing.T, url, service string) domain.Submission {
	t.Helper()
	p := e.players[e.next]
	e.next++
	s, err := e.subs.Create(context.Background(), e.club.ID, e.round.ID, p.ID, store.Song{
		Title: "T", Artist: "A", URL: url, URLService: service, LinkSource: "manual", SongKey: p.Name,
	}, e.now)
	require.NoError(t, err)
	return s
}

type row struct {
	Status   string
	Attempts int
	Next     sql.NullString
	Error    sql.NullString
	File     string
}

func (e *env) row(t *testing.T, subID int64) row {
	t.Helper()
	var r row
	require.NoError(t, e.db.QueryRow(
		`SELECT status, attempts, next_attempt_at, error, file_name FROM submission_media WHERE submission_id = ?`, subID).
		Scan(&r.Status, &r.Attempts, &r.Next, &r.Error, &r.File))
	return r
}

func (e *env) count(t *testing.T, q string, args ...any) int {
	t.Helper()
	var n int
	require.NoError(t, e.db.QueryRow(q, args...).Scan(&n))
	return n
}

// runs is how many times the fake yt-dlp was started.
func (e *env) runs(t *testing.T) int {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(e.dir, tmpDirName, "runs"))
	if os.IsNotExist(err) {
		return 0
	}
	require.NoError(t, err)
	return len(b) / len("run\n")
}

func (e *env) pass(t *testing.T) bool {
	t.Helper()
	ran, err := e.w.pass(context.Background())
	require.NoError(t, err)
	return ran
}

func TestWorkerDownloadsAndStoresAudio(t *testing.T) {
	e := newEnv(t, 1)
	s := e.add(t, "AAAAAAAAAAA")

	require.True(t, e.pass(t))
	r := e.row(t, s.ID)
	require.Equal(t, "ready", r.Status)
	b, err := os.ReadFile(filepath.Join(e.dir, r.File))
	require.NoError(t, err)
	require.Equal(t, "audio\n", string(b))

	entries, err := os.ReadDir(filepath.Join(e.dir, tmpDirName))
	require.NoError(t, err)
	require.Len(t, entries, 1, "only the stub's run log is left; the job dir is gone")

	require.False(t, e.pass(t), "nothing more to do")
	require.Equal(t, 1, e.runs(t))
}

func TestWorkerPermanentFailuresAreNotRetried(t *testing.T) {
	for id, want := range map[string]string{"BBBBBBBBBBB": "break-match-filters", "CCCCCCCCCCC": "max-filesize"} {
		t.Run(id, func(t *testing.T) {
			e := newEnv(t, 1)
			s := e.add(t, id)
			require.True(t, e.pass(t))
			r := e.row(t, s.ID)
			require.Equal(t, "failed", r.Status)
			require.Contains(t, r.Error.String, want, "the reason is kept for the admin")
			require.False(t, r.Next.Valid)
			require.False(t, e.pass(t))
			require.Equal(t, 1, e.runs(t))
		})
	}
}

func TestWorkerTransientFailureIsLeftForARetry(t *testing.T) {
	e := newEnv(t, 1)
	s := e.add(t, "DDDDDDDDDDD")

	require.True(t, e.pass(t))
	r := e.row(t, s.ID)
	require.Equal(t, "pending", r.Status)
	require.Equal(t, 1, r.Attempts)
	require.Contains(t, r.Error.String, "429")
	require.False(t, e.pass(t), "not due yet")

	e.now = e.now.Add(time.Hour)
	require.True(t, e.pass(t))
	require.Equal(t, 2, e.runs(t))
}

func TestWorkerSkipsLinksItWillNotFetch(t *testing.T) {
	e := newEnv(t, 2)
	sp := e.addURL(t, "https://open.spotify.com/track/abc", "spotify")
	lan := e.addURL(t, "http://192.168.1.5/song.mp3", "other")

	require.True(t, e.pass(t))
	require.True(t, e.pass(t))
	require.Equal(t, "skipped", e.row(t, sp.ID).Status)
	require.Equal(t, "skipped", e.row(t, lan.ID).Status)
	require.Zero(t, e.runs(t), "yt-dlp is never started for them")
}

func TestWorkerTimeoutIsATransientFailure(t *testing.T) {
	e := newEnv(t, 1)
	e.w.YT.Timeout = 300 * time.Millisecond
	s := e.add(t, "EEEEEEEEEEE")

	require.True(t, e.pass(t))
	r := e.row(t, s.ID)
	require.Equal(t, "pending", r.Status)
	require.Equal(t, 1, r.Attempts)
	require.Contains(t, r.Error.String, "timed out")
}

func TestWorkerShutdownRecordsNothing(t *testing.T) {
	e := newEnv(t, 1)
	s := e.add(t, "FFFFFFFFFFF") // takes a second

	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	_, err := e.w.pass(ctx)
	require.NoError(t, err)

	r := e.row(t, s.ID)
	require.Equal(t, "pending", r.Status, "left for the next start")
	require.Zero(t, r.Attempts, "a shutdown is not a failure")
	entries, err := os.ReadDir(filepath.Join(e.dir, tmpDirName))
	require.NoError(t, err)
	require.Len(t, entries, 1, "job dir removed")
}

// A failed rename must never be recorded as a finished download, and must not
// make the worker re-download the same song at once.
func TestWorkerRenameFailureIsRecordedAsAFailure(t *testing.T) {
	e := newEnv(t, 1)
	s := e.add(t, "AAAAAAAAAAA")
	require.NoError(t, os.Mkdir(filepath.Join(e.dir, e.row(t, s.ID).File), 0o700))

	require.True(t, e.pass(t))
	r := e.row(t, s.ID)
	require.Equal(t, "pending", r.Status)
	require.Equal(t, 1, r.Attempts)
	require.Contains(t, r.Error.String, "store audio")
	require.True(t, r.Next.Valid)

	require.False(t, e.pass(t))
	require.Equal(t, 1, e.runs(t))
}

// If the outcome cannot be written (disk full, say), Run must wait rather than
// download the same song again in a tight loop.
func TestWorkerRunWaitsWhenItCannotRecordAnOutcome(t *testing.T) {
	e := newEnv(t, 1)
	e.add(t, "AAAAAAAAAAA")
	_, err := e.db.Exec(`CREATE TRIGGER no_writes BEFORE UPDATE ON submission_media BEGIN SELECT RAISE(ABORT, 'disk full'); END`)
	require.NoError(t, err)
	e.w.Poll, e.w.ErrorWait = 10*time.Millisecond, 300*time.Millisecond

	ctx, cancel := context.WithTimeout(context.Background(), 700*time.Millisecond)
	defer cancel()
	e.w.Run(ctx)

	require.GreaterOrEqual(t, e.runs(t), 1)
	require.LessOrEqual(t, e.runs(t), 3, "about one download per ErrorWait, not a hot loop")
}

func TestWorkerRunStopsWhenCancelled(t *testing.T) {
	e := newEnv(t, 1)
	e.w.Poll = time.Hour
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { e.w.Run(ctx); close(done) }()
	time.Sleep(50 * time.Millisecond)
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not return after cancel")
	}
}

// Deleting a submission while its download is running: the finished file must
// not stay behind, and a submission that reuses the id must get its own file.
func TestWorkerDeleteDuringDownloadLeavesNoFileEvenWithIdReuse(t *testing.T) {
	e := newEnv(t, 2)
	ctx := context.Background()
	old := e.add(t, "AAAAAAAAAAA")
	job, ok, err := e.media.Next(ctx, e.now)
	require.NoError(t, err)
	require.True(t, ok)

	require.NoError(t, e.subs.Delete(ctx, e.club.ID, e.round.ID, old.ID))
	e.next = 0
	again := e.add(t, "AAAAAAAAAAA")
	require.Equal(t, old.ID, again.ID, "the id is reused; that is the case under test")

	require.NoError(t, e.w.process(ctx, job), "the download finishes after the delete")
	require.FileExists(t, filepath.Join(e.dir, job.FileName))
	require.Zero(t, e.count(t, `SELECT COUNT(*) FROM submission_media WHERE status = 'ready'`), "the stale job completed nothing")

	// The next pass unlinks the stale file, then downloads for the new row.
	require.True(t, e.pass(t))
	require.NoFileExists(t, filepath.Join(e.dir, job.FileName))
	r := e.row(t, again.ID)
	require.Equal(t, "ready", r.Status)
	require.NotEqual(t, job.FileName, r.File)
	require.FileExists(t, filepath.Join(e.dir, r.File))
	require.Zero(t, e.count(t, `SELECT COUNT(*) FROM media_trash`))
}

// closeRound votes (if favorite is given, by the first other submitter) and
// takes the round through to closed.
func (e *env) closeRound(t *testing.T, subs []domain.Submission, favorite, bestFit int) {
	t.Helper()
	ctx := context.Background()
	require.NoError(t, e.rounds.ForceAdvance(ctx, e.club.ID, e.round.ID, e.now))
	voter := subs[2]
	guesses := map[int64]int64{}
	for _, s := range subs {
		if s.PlayerID != voter.PlayerID {
			guesses[s.ID] = s.PlayerID
		}
	}
	require.NoError(t, store.NewBallots(e.db).Create(ctx, e.club.ID, domain.Ballot{
		RoundID: e.round.ID, VoterID: voter.PlayerID,
		FavoriteSubmissionID: subs[favorite].ID, BestFitSubmissionID: subs[bestFit].ID, Guesses: guesses,
	}, e.now))
	require.NoError(t, e.rounds.ForceAdvance(ctx, e.club.ID, e.round.ID, e.now))
	require.NoError(t, e.rounds.Publish(ctx, e.club.ID, e.round.ID, e.now))
}

// When a round closes, only the favourite's audio stays on disk.
func TestWorkerClosingARoundRemovesLosersFilesButNotTheFavourites(t *testing.T) {
	e := newEnv(t, 3)
	subs := []domain.Submission{e.add(t, "AAAAAAAAAAA"), e.add(t, "AAAAAAAAAAA"), e.add(t, "AAAAAAAAAAA")}
	var files []string
	for range subs {
		require.True(t, e.pass(t))
	}
	for _, s := range subs {
		files = append(files, e.row(t, s.ID).File)
	}

	e.closeRound(t, subs, 0, 1)
	require.False(t, e.pass(t), "housekeeping only")
	require.FileExists(t, filepath.Join(e.dir, files[0]))
	require.NoFileExists(t, filepath.Join(e.dir, files[1]), "best fit is not the favourite")
	require.NoFileExists(t, filepath.Join(e.dir, files[2]))
	require.Equal(t, "ready", e.row(t, subs[0].ID).Status)
}

// A favourite whose download had not finished when the round closed is still
// fetched, and nothing else is.
func TestWorkerKeepsFetchingAFavouriteAfterTheRoundCloses(t *testing.T) {
	e := newEnv(t, 3)
	subs := []domain.Submission{e.add(t, "AAAAAAAAAAA"), e.add(t, "AAAAAAAAAAA"), e.add(t, "AAAAAAAAAAA")}
	e.closeRound(t, subs, 1, 0)

	require.True(t, e.pass(t))
	require.False(t, e.pass(t))
	require.Equal(t, "ready", e.row(t, subs[1].ID).Status)
	require.Equal(t, 1, e.runs(t))
}

func TestPrepare(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "audio")
	require.NoError(t, Prepare(dir))
	info, err := os.Stat(dir)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o700), info.Mode().Perm())

	// Leftovers from an interrupted run go; finished audio stays.
	require.NoError(t, os.MkdirAll(filepath.Join(dir, tmpDirName, "job"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "keep.m4a"), []byte("x"), 0o600))
	require.NoError(t, Prepare(dir))
	require.NoDirExists(t, filepath.Join(dir, tmpDirName))
	require.FileExists(t, filepath.Join(dir, "keep.m4a"))

	blocker := filepath.Join(t.TempDir(), "file")
	require.NoError(t, os.WriteFile(blocker, nil, 0o600))
	require.Error(t, Prepare(filepath.Join(blocker, "audio")), "an unusable directory is an error, not a silent no-op")
}
