# Music Club: Design Document

A small web app for groups of friends running a monthly music club. Each month one member picks a theme, everyone submits a song, everyone listens, votes and guesses who chose what, and points are tallied. The app supports multiple independent groups ("clubs") from day one, though it is expected to start with one.

## 1. Goals and Non-Goals

**Goals**
- Single Docker container, single binary, single SQLite file.
- Server-rendered HTML with HTMX for interactivity. No JS build step, no SPA.
- Small codebase a single person can hold in their head.
- The rules live in the database: constraints and triggers refuse anything invalid, and scoring is one well-tested view, so neither depends on application code remembering to check.
- Every piece of data and every URL is scoped to a club, so adding a second group later needs no migration or refactor.
- Song link matching (YouTube Music) is a convenience, never a dependency: if every external service is down or unconfigured, players can still submit by pasting a URL.

**Non-goals (for now)**
- Authentication and accounts (see §8.4 for a stopgap).
- People belonging to several clubs under one identity (a person in two clubs is simply two `players` rows).
- Embedded players, streaming or playlist export (the app matches and stores links, but players listen on the service itself).
- Horizontal scaling. One process, one writer.

## 2. Tech Stack

| Concern | Choice | Why |
|---|---|---|
| Language | Go (1.22+) | Single static binary, great stdlib |
| Router | `net/http` stdlib `ServeMux` (method + path patterns) | No dependency needed since Go 1.22 |
| DB | SQLite via `modernc.org/sqlite` (pure Go) | No CGO, so a single static binary |
| DB access | `database/sql` + hand-written queries (optionally `sqlc` later) | Explicit, easy to read |
| Migrations | Embedded `.sql` files + tiny runner (or `pressly/goose`) | Runs at startup |
| Templates | `templ` (recommended) or `html/template` | Type-safe components; `html/template` is fine if you want zero codegen |
| Interactivity | HTMX (vendored, served from `/static`) | Partial swaps, no client state |
| Styling | One small hand-written CSS file (or Pico.css / Simple.css) | Keep it light |
| Music link lookup | Unofficial YouTube Music client (`ytmusicapi`) behind a small `Provider` interface (§5.5) | Optional; the app works without it |

## 3. The Rules (as implemented)

**Submitting**
1. Each player submits exactly one song per round, and once a season may add a **bonus track** to one. Once submitted, it cannot be changed, though admins can delete a submission if needed.
2. Duplicate songs are allowed. Duplicates are detected by a normalised `song_key` (§5.3).

Every submission must carry a listening link. The server suggests matches for the typed artist and title (YouTube Music first, see §5.5); the player confirms one, or if none is right, pastes their own URL.

**Voting**
3. Each player casts exactly one **Favourite Song** vote and exactly one **Best Fit for Theme** vote.
4. The two votes must be for different songs.
5. Each player also guesses who submitted each song, as a **full assignment**: every song other than their own is mapped to a distinct player (no player is used twice). Voters are told which songs are bonus tracks, and guess those separately, so a player can be used once for each kind.
6. Reveals (who submitted what, tallies, guesses, comments) only appear after the round is closed.

**Points** (all awarded to the song's submitter unless stated)
| Event | Points |
|---|---|
| Each vote cast for your song, in either category | +1 per vote |
| **Trendsetter:** you were the first to submit a song that others also submitted | +1 per other player who submitted the same song |

Guesses do **not** earn points; they feed statistics only. Nor does having the most votes in a category (ties share it), which is a **win**: a player's overall wins are those in both categories.

**Seasons**
- A **season** is one round per player, each picking a theme once, plus a final round: the **best of the best**.
- Every active player must pick before the final, including anyone who joins mid-season. Retired players don't hold it up.
- The final is between the favourite-vote winners of the season's rounds (ties included). Each player casts one vote, not for their own song. There is no theme, submitting or guessing, and it earns no points. Tied winners are joint songs of the season.
- Publishing the final ends the season. The next starts at once, with scores from zero; past seasons stay viewable.

**Tracked each month and cumulatively**
- Winner(s) of **Best Song** (most favourite votes), **Best Theme Fit** (most best-fit votes) and **Overall** (most votes combined across both categories).
- Correct-guess percentages, plus who is easiest and hardest to guess.
- Points leaderboard.

## 4. Lifecycle

A **Round** belongs to one club and moves through a linear state machine:

```
 theme_pending ──► submitting ──► voting ──► review ──► closed
      │                │             │          │          │
  admin kicks off  picker sets    all songs   admin picks  results public,
  round; picker    theme; 2-week  are in;     favourite    scores written,
  chosen randomly  window opens   listen+vote  quotes       stats updated
```

| Phase | Who acts | What happens |
|---|---|---|
| `theme_pending` | Admin, then picker | Admin starts the round; a picker is chosen at random (§5.4). The picker sets the theme, or an admin does it for them. |
| `submitting` | Everyone | ~2 weeks. One song per player. Submitting is two steps: enter artist + title, then confirm a suggested link match or paste a URL (§5.5). Players can see who has submitted, not what. |
| `voting` | Everyone | Remaining ~2 weeks. Anonymous, shuffled list. Each player fills in one ballot. |
| `review` | Admin only | Voting is over. Admin sees tallies, fixes any wrongly detected duplicates, and picks favourite quotes for the winning songs. Players see "results coming soon". |
| `closed` | Nobody | Admin presses **Publish**. Results, scores and stats become visible to everyone. |

A club has at most one round that isn't `closed` at a time; starting another is refused until it is published.

Transitions:
- Admin starts round → `theme_pending` (round row created, picker chosen).
- Picker or admin submits theme → `submitting` (deadline = now + `submission_days`).
- Submission deadline passes **or** an admin advances it → `voting`. It doesn't move on once everyone has submitted, so that there is time to add a bonus track (deadline = now + `voting_days`).
- Voting deadline passes **or** all active players have voted → `review`.
- Admin publishes → `closed`.

A season's final skips the first two: it starts at `voting`. Publishing it closes the season and opens the next.

The database enforces this: a trigger refuses any other change of phase, and `CHECK` constraints tie each phase to the data it needs (§6).

The scheduler **never creates rounds and never publishes**; it only advances `submitting → voting → review`. Advancing is idempotent and also runs lazily on page loads, so correctness never depends on the ticker alone.

## 5. Architecture

```
┌────────────────────────── Docker container ──────────────────────────┐
│                                                                      │
│  Browser ──HTTP──► net/http server  (/c/{club}/...)                  │
│   (HTMX)             │                                               │
│                      ▼                                               │
│               ┌─────────────┐   renders    ┌──────────────┐          │
│               │  handlers   │─────────────►│  templ views │          │
│               └──────┬──────┘              └──────────────┘          │
│                      │ calls                                         │
│        ┌─────────────┼──────────────┐                                │
│        ▼             ▼              ▼                                │
│   ┌─────────┐  ┌───────────┐  ┌───────────┐                         │
│   │  store  │  │  rounds   │  │   stats   │  (reads the views)      │
│   │ (SQL)   │  │ (lifecycle│  │           │                         │
│   └────┬────┘  │  service) │  └───────────┘                         │
│        │       └─────┬─────┘                                         │
│        ▼             ▲                                               │
│   SQLite file    scheduler goroutine (ticker)                        │
│   /data/club.db                                                      │
└──────────────────────────────────────────────────────────────────────┘
```

Layering rule: dependencies point downward only. `store` and `stats` know SQL; `handlers` know HTTP; nothing imports `handlers`.

**Club scoping rule:** a middleware resolves `{club}` (slug) to a `Club` once per request and puts it on the context. Every `store` function that touches club data takes a `clubID` (or a `roundID` already verified to belong to that club). There is no query that reads across clubs except the club list.

### 5.1 Project Layout

```
musiclub/
├── cmd/
│   └── musiclub/
│       └── main.go            # wiring; also tiny subcommands: `club add`, `healthcheck`
├── internal/
│   ├── config/                # env var parsing
│   ├── db/
│   │   ├── db.go              # open SQLite, pragmas, run migrations
│   │   └── migrations/
│   │       ├── 0001_tables.sql    # tables and constraints
│   │       ├── 0002_views.sql     # scoring and statistics
│   │       ├── 0003_triggers.sql  # state machine and phase-dependent rules
│   │       └── 0004_audio.sql     # downloaded audio
│   ├── domain/                # plain structs + enums (Club, Round, Submission, Ballot...)
│   ├── store/                 # all SQL lives here; one file per aggregate
│   │   ├── clubs.go
│   │   ├── errors.go          # maps the database's refusals to Go errors
│   │   ├── audio.go
│   │   ├── players.go
│   │   ├── rounds.go
│   │   ├── submissions.go
│   │   ├── ballots.go
│   │   ├── link_cache.go
│   │   ├── quotes.go
│   │   └── scores.go
│   ├── songkey/               # PURE: normalise artist/title/URL into a duplicate-detection key
│   ├── linkresolver/          # Provider interface, YouTube Music client, cache, URL validation
│   ├── media/                 # optional: downloads songs with yt-dlp
│   ├── rounds/                # lifecycle service: kickoff, picker, advance phases, publish
│   ├── stats/                 # read-side queries for monthly + cumulative views
│   ├── web/
│   │   ├── server.go          # mux, middleware (logging, recover, club, current-player, admin)
│   │   ├── handlers_*.go      # one file per area
│   │   └── views/             # *.templ (or *.html) components
│   └── scheduler/             # ticker that advances every club's rounds
├── static/
│   ├── htmx.min.js
│   ├── carousel.js
│   ├── player.js
│   ├── jukebox.css
│   ├── sriracha.woff2
│   └── style.css
├── Dockerfile
├── Makefile
└── go.mod
```

Static files and migrations are embedded with `//go:embed`, so the binary is fully self-contained.

### 5.2 SQLite Configuration

Set on open: `journal_mode=WAL`, `foreign_keys=ON`, `busy_timeout=5000`, `synchronous=NORMAL`. Use a single `*sql.DB` with `SetMaxOpenConns(1)` for writes (or a separate read pool). At this scale a single connection is plenty and avoids `SQLITE_BUSY` entirely.

### 5.3 Duplicate Detection (`internal/songkey`)

Trendsetter points depend on knowing two submissions are "the same song", so this is worth making deliberate.

- `song_key` is computed on every submit from **artist + title**, normalised: lowercase, Unicode-folded, punctuation stripped, and noise removed (`feat. ...`, `(Remastered 2011)`, `- Single Version`, etc.). Artist+title is used rather than the URL because the same song on Spotify and YouTube has different URLs.
- The key is stored on the submission and is **admin-editable during `review`**, so a missed duplicate (typo, different spelling) can be merged, or a false positive split, before results are published.
- **Canonical metadata beats typing.** When the player confirms a matched candidate, the stored `artist`/`title` (and therefore the `song_key`) come from the service's metadata rather than the player's typing, so two players who pick the same track end up with the same key even if they typed it differently. The matched `external_id` (§5.5) is kept too, and the review page flags submissions that share an `external_id` but have different keys.
- **Order:** the "first" submitter is determined by `submissions.submitted_at`. Ties on timestamp fall back to lowest `id`.
- **No duplicate warning at submit time.** Telling a player "someone has already picked this" would leak information about the other submissions before voting. Duplicates are only surfaced to the admin during review.

### 5.4 Theme-Picker Selection

"Randomly selected" should still be fair, so everyone picks once per season: starting a round picks uniformly at random (in Go) from the `still_to_pick` view, the active players who haven't picked this season. When it is empty, starting a round starts the season's final instead.

The picker never changes. If they're unavailable, an admin sets the theme for them, and it still counts as their pick.

### 5.5 Link Matching (`internal/linkresolver`)

During the submission stage the server looks up the song the player typed and offers matching listening links, so voters get a one-click "Listen" button instead of a hand-pasted URL of uneven quality.

**The provider is the unofficial YouTube Music client** [`github.com/prettyirrelevant/ytmusicapi`](https://pkg.go.dev/github.com/prettyirrelevant/ytmusicapi) (a Go take on Python's `ytmusicapi`). There is no official YouTube Music API; the client emulates the web app using headers copied from a logged-in browser, so it can break without notice and sits in a grey area of YouTube's terms. That is acceptable here because matching is a convenience (§1), and everything sits behind a one-method `Provider` interface so it can be swapped.

- **Setup:** follow the library's README to turn a copied request into `ytmusic_headers.json`, and pass its contents in `YTMUSIC_HEADERS_JSON` (§12). The value carries a logged-in Google session cookie: treat it as a secret, and prefer a throwaway account.
- **What it returns:** only the video ID, title and artists for each result, with no album, thumbnail or duration. Searches use the "songs" filter and every result links to `https://music.youtube.com/watch?v={id}`.
- **Library quirks the code works around:** `Setup()` panics on missing or bad headers, so `SetupYTMusic` validates them first and the app starts without matching if they are unset; it cannot find `__Secure-3PAPISID` unless that cookie is first, so the cookie header is normalised; it takes no `context` and parses with unchecked indexing, so each search runs in a goroutine that the 3s deadline can abandon and that turns a panic into an error.

```go
package linkresolver

type Match struct {
    ExternalID string // video ID
    URL        string // https://music.youtube.com/watch?v={id}
    Title      string
    Artist     string
}

type Provider interface {
    Search(ctx context.Context, artist, title string) ([]Match, error)
}

type Resolver struct { /* provider, cache, limiter */ }

// Candidates: <= 2 results, 3s timeout, cache first. No provider: no candidates.
func (r *Resolver) Candidates(ctx context.Context, artist, title string) ([]Match, error)
```

With no headers configured, the flow below collapses to the manual URL box.

**Flow**

```
 Player            Browser (HTMX)             Server                       YouTube Music
   │  artist+title      │                        │                               │
   ├───────────────────►│ POST …/submission/search                               │
   │                    ├───────────────────────►│ cache? ─ miss ─► Search ──────►│ YT Music
   │                    │◄── candidate cards ────┤◄──────────────────────────────┤
   │  pick one          │                        │
   │  (or "none of these → paste my own URL")    │
   ├───────────────────►│ POST …/submission      │
   │                    ├───────────────────────►│ validate, save submission
   │                    │◄── "saved ✓" ──────────┤
```

1. The player fills in artist and title and presses **Find song**. (A button, not search-as-you-type, to save API quota.)
2. `POST …/submission/search` returns an HTMX fragment of up to two candidate cards: artist, title and a "preview" link that opens in a new tab. Each card is a radio option carrying its data in hidden fields.
3. The last option is always **"None of these, I'll paste my own link"**, which reveals a URL input (a small `hx-get` fragment).
4. `POST …/submission` saves the song. Choosing a candidate stores `link_source = 'matched'` plus the candidate's canonical artist/title (§5.3). Pasting stores `link_source = 'manual'` with the player's own artist/title.
5. During voting each song shows a **Listen** button (`submissions.url`).

**Graceful degradation.** If the provider is unconfigured, errors, times out or returns nothing, the fragment says "Couldn't find matches, paste a link instead" and shows the URL box directly. Submission is never blocked by an external service.

**Trust and validation (server-side, because candidates round-trip through hidden fields)**
- URLs must parse and use `http` or `https`; `javascript:`, `data:` and the like are rejected; length is capped.
- A `matched` link must start with `https://music.youtube.com/watch?v=`, the only form the provider produces; anything else is refused.
- For `manual` links any http(s) host is accepted (Bandcamp, SoundCloud, ...). The server never fetches a pasted URL, which avoids SSRF. Known hosts (YouTube Music, Spotify, Qobuz) are classified into `url_service` and tracking parameters such as `si=` are stripped; anything else is `other`.
- All stored links are rendered with `target="_blank" rel="noopener noreferrer nofollow"`.

**Anonymity.** Search results go only to the player searching. The cache is internal and never displayed, so nothing about other players' songs leaks during the submission stage.

**Caching and rate limiting.** Provider responses are cached in `link_cache` keyed by `("ytmusic", normalised "artist|title")` with a TTL (default 7 days). A process-wide semaphore caps concurrent outbound calls. At ~10 players a month this is more than enough.

### 5.6 Audio (`internal/media`)

Optional: with `YTDLP_PATH` set, songs are downloaded as they are submitted and can be played on the page during voting. Only single YouTube, SoundCloud and Bandcamp tracks are fetched, and failures are retried hourly. Audio is stored as it comes, without conversion. Any song without audio still has its link.

The audio is stored in the database, so the same rules and backups cover it. A round's favourites are kept for the season's final, and everything is deleted when the next season starts.

## 6. Database Schema

The schema is the authority on the rules. It is in `internal/db/migrations`, and is not repeated here:

| File | Holds |
|---|---|
| `0001_tables.sql` | Tables, with every rule a constraint can express |
| `0002_views.sql` | Scoring and statistics, all derived (§7) |
| `0003_triggers.sql` | The round state machine, and rules that depend on the phase or on other rows |
| `0004_audio.sql` | Downloaded audio: which songs to fetch, when they can be played, when they are deleted (§5.6) |

**Why `club_id` and `round_id` are repeated:** submissions and ballots carry their `club_id`, and guesses their `round_id`, as part of composite foreign keys. That way a song, vote or guess can only refer to players and songs from its own club and round, and the copies can't disagree.

### 6.1 Where Each Rule Is Enforced

| Rule | Enforced by |
|---|---|
| Phases go forward one step at a time | Trigger |
| Each phase has the theme and dates it needs | `CHECK` |
| One open round per club; one per month; nobody picks twice in a season; one final and one open season | Unique indexes |
| The final waits for every active player to pick; closing it ends the season and opens the next | Triggers |
| A round's picker, season and kind never change | Trigger |
| Final votes: while voting, from active players, for a finalist that isn't their own, once | Trigger, `UNIQUE` |
| One song and one ballot per player per round; one bonus track per player per season | `UNIQUE` |
| Songs only in `submitting`, ballots only in `voting`, before the deadline, from active players | Triggers |
| Favourite and best fit are different songs | `CHECK` |
| Votes are for songs in this round | Foreign keys |
| No voting for your own song *(assumption, see §13)* | Trigger |
| Guesses name this round's submitters, each at most once for main songs and once for bonus tracks | Trigger |
| No guessing your own song or yourself | Trigger |
| Songs on a ballot can't be deleted | Foreign keys |
| No song can be deleted after voting | Trigger |
| Quotes only in `review`, only for a song in a category it won | Trigger |
| Song keys change only in `review` or `closed` | Trigger |
| A club keeps an active admin | Trigger |
| Audio plays only while voting | `playable` view |
| Closing a round deletes its audio, except favourites; closing the season deletes those too | Triggers |
| **Full assignment:** a guess for every song but the voter's own | Trigger on the `cast_ballots` view, which takes a whole ballot at once |
| Link validation (§5.5), song keys (§5.3) | `linkresolver`, `songkey` |

Triggers refuse a write by raising a short code such as `wrong_phase`. `store.ruleError` turns those codes, and constraint failures, into Go errors that handlers can show.

## 7. Scoring

Scores are never stored: the `score_events` view derives them from ballots and submissions, with one row per point. It covers only `closed` rounds, so nothing can leak early. `all_score_events`, `all_guess_results` and `all_player_rounds` cover every phase, for the admin's results preview of a round in review; like `votes` and `winners`, players must not see them before a round closes. Changing a rule, or a song key, changes past results too.

| View | Holds |
|---|---|
| `votes` | Each ballot as two rows, one per category |
| `tallies` | The votes for each song |
| `winners` | The most-voted song(s) per round in `favorite`, `best_fit` and `overall`, and in `season` for a final. Ties share; no votes, no winner |
| `finalists`, `still_to_pick` | The songs in a season's final; who has yet to pick a theme |
| `score_events` | **The scoring rules:** `*_vote` and `trendsetter`, one row per point |
| `guess_results` | Every guess and whether it was right |
| `player_rounds` | How every player did in each closed round: points, votes, wins and guesses. All player statistics are sums of this |
| `checklist` | Who has submitted or voted in the current phase |
| `round_details` | Rounds as pages show them: season number, picker's name, current deadline |
| `cast_ballots` | Ballots with their guesses as JSON; inserting into it casts a whole ballot |

`votes`, `tallies` and `winners` include rounds that aren't closed, for the admin's review page. Player-facing code must not read them before a round closes.

## 8. Routes and HTMX Interaction

Everything club-specific lives under `/c/{club}`. Full-page routes render complete HTML. HTMX endpoints return **fragments**; handlers check `HX-Request` to return either the fragment or the full page, so every URL still works without JS.

### 8.1 Routes

| Method | Path | Purpose |
|---|---|---|
| GET | `/healthz` | Liveness for Docker |
| GET | `/c/{club}` | Club home: current round, phase, countdown |
| GET | `/c/{club}/whoami` | "Who are you?" player picker (§8.4) |
| POST | `/c/{club}/whoami` | Set the player cookie |
| GET | `/c/{club}/rounds` | All rounds with themes and winners |
| GET | `/c/{club}/rounds/{month}` | Round page; content depends on phase (§8.2) |
| POST | `/c/{club}/rounds/{month}/theme` | Picker or admin sets theme (`theme_pending`) |
| POST | `/c/{club}/rounds/{month}/submission/search` | Fragment: candidate link matches for the typed artist + title (§5.5) |
| GET | `/c/{club}/rounds/{month}/submission/manual-url` | Fragment: the "paste my own URL" input |
| POST | `/c/{club}/rounds/{month}/submission` | Create/update the current player's song (matched candidate or manual URL) |
| GET | `/c/{club}/rounds/{month}/vote` | Ballot form (`voting`) |
| POST | `/c/{club}/rounds/{month}/ballot` | Save ballot + guesses, or the vote in a final |
| GET | `/c/{club}/rounds/{month}/songs/{id}/audio` | A song's audio, during voting (§5.6) |
| GET | `/c/{club}/rounds/{month}/results` | Results (`closed` only; 404/redirect otherwise). Admins also see it in `review`, as a preview with a text box per section for their notes |
| GET | `/c/{club}/stats` | Past rounds, leaderboard and stats for the open season, `?season=N` or `?season=all` |
| GET | `/c/{club}/stats/players/{id}` | Per-player drill-down |
| GET | `/c/{club}/admin` | Admin dashboard: players, current round |
| POST | `/c/{club}/admin/players` | Add / deactivate players, toggle admin |
| POST | `/c/{club}/admin/rounds` | **Kick off a round** (month; picker chosen randomly) |
| GET | `/c/{club}/admin/rounds/{month}/review` | Review page: tallies, duplicates, candidate quotes |
| POST | `/c/{club}/admin/rounds/{month}/submissions/{id}/delete` | Delete a submission (e.g. if a player chose the wrong song) |
| POST | `/c/{club}/admin/rounds/{month}/song-keys` | Edit a submission's `song_key` (merge/split duplicates) |
| POST | `/c/{club}/admin/rounds/{month}/quotes` | Add / remove / reorder featured quotes |
| POST | `/c/{club}/admin/rounds/{month}/notes` | Save the admin's notes for the results page (`review` only; plain text, one per section, blank removes) |
| POST | `/c/{club}/admin/rounds/{month}/publish` | Publish: close the round |

Club creation is deliberately **not** a web route for now: use the CLI (`musiclub club add --slug friends --name "Friday Friends"`), which keeps the exposed surface small. Easy to add a site-admin page later.

### 8.2 Round Page by Phase

The round and results pages open with a trail of season (linking to its stats), round and phase, then the theme as its heading with the picker's name under it.

| Phase | Shows |
|---|---|
| `theme_pending` | "Waiting on **Sam** to pick a theme." The picker sees the theme form. |
| `submitting` | Theme, deadline countdown, two-step submission form (artist + title, then pick a suggested match or paste a URL; §5.5), "who has submitted" checklist (names only, never songs). |
| `voting` | Anonymised, shuffled songs as jukebox title strips (`jukebox.css`; the centre box, for the submitter's name, stays empty) in a carousel, with keys for the current one: a link key (its primary link) and, once its audio is downloaded, a Play key. Above them is the song last played, which also plays and pauses it. It swipes and snaps in CSS alone; `carousel.js` adds arrows and a star per song. Then the ballot form, collapsed in a `<details>` until opened; once they have voted, the "who has voted" checklist instead. |
| `review` | Players: "Voting is closed. Results are coming soon." Admin: link to the review page. |
| `closed` | Full reveal: the winners as title strips, who chose what, tallies, **featured quotes** for the winning songs, the admin's notes, points breakdown, monthly stats. |

### 8.3 HTMX Usage (keep it modest)

- **Submission form:** step 1 (artist + title) `hx-post`s to `…/submission/search` and swaps in the candidate cards (with a "none of these, paste my own link" option that swaps in the URL input); step 2 `hx-post`s the choice and swaps the form for a "saved ✓" version. A loading indicator (`hx-indicator`) covers the up-to-3s lookup.
- **Ballot form:** a single page with three sections: favourite, best fit, guesses. `hx-post` on submit; validation errors come back as a fragment ("favourite and best fit must be different songs").
- **Guess assignment:** each song has a `<select>` of players. On change, `hx-post` to a small endpoint that re-renders the set of selects with already-chosen players disabled in the others, so the full-assignment rule is enforced as you fill it in. The server re-validates on submit regardless.
- **Duplicate-song handling in the ballot:** duplicates appear as separate entries (§13), shuffled like any other.
- **Player:** not HTMX, since Safari only plays sound started directly by a tap. `player.js` makes each Play button play or pause its song in one hidden audio element. Without JS the buttons are links to the audio.
- **Status checklists:** `hx-get` with `hx-trigger="every 30s"` on the "who has submitted/voted" fragment. This is the only polling.
- **Admin quote picker:** on the review page, each winning song shows all comments for that category as a list; clicking "feature" does an `hx-post` that moves the comment (editable text) into the featured list.
- **Stats:** tabs via `hx-get` + `hx-target="#stats-body"`.

### 8.4 Current Player and Admin Without Auth

For now: `/c/{club}/whoami` explains how the club works (with an FAQ) and shows a list of the club's players (the club's home page sends anyone unknown there); choosing one stores their `player_id` in a signed cookie (one cookie per club, e.g. `mc_{slug}`). A middleware reads it and puts the `Player` on the context. Admin routes additionally require `player.is_admin`. Because the first admin can't be created through the web UI, `musiclub player add --club SLUG --name NAME [--admin]` bootstraps players from the CLI; the admin page refuses to retire or demote a club's last active admin. This is a convenience, not security. Anyone in the club can pick anyone. Strangers are kept out by the slug: `musiclub club add` generates a random one (128 bits, hex), so the club link doubles as its password, and no page lists the clubs. `musiclub club list` recovers a lost link and `musiclub club rotate` replaces a leaked one. It does give a clean seam: when real auth is added later, only this middleware changes.

## 9. Statistics

All computed with SQL over the views in §7, filtered by `club_id` (and `round_id` for monthly views). Nothing is cached; at this size every query is instant. Stats pages only show data from `closed` rounds.

### 9.1 Monthly

- **Winners:** Best Song (most favourite votes), Best Theme Fit (most best-fit votes), and Overall (favourite + best-fit votes combined). Ties list all winners. Shown with submitter, vote counts and featured quotes.
- **Points** per player, broken down by event kind (votes, trendsetter), as bars; zero scorers included.
- **Reviews:** every vote and comment, under its song.
- **Points of interest:** best, worst and most improved guessers; easiest and trickiest songs; best bonus track.
- **Season so far:** points over time, guess percentages and wins, up to this round rather than today.
- **Guessing:**
  - Per guesser: percentage of their guesses that were correct.
  - **Per submitter ("guessability"):** of all guesses made about this player's song, what percentage named them. Highest = *easiest to guess*, lowest = *hardest to guess*.

A guess is correct when `guesses.guessed_player_id = submissions.player_id` for that submission.

```sql
-- guessability per submitter for one round
SELECT s.player_id,
       COUNT(*)                                                     AS guesses_about_me,
       SUM(g.guessed_player_id = s.player_id)                       AS correct,
       100.0 * SUM(g.guessed_player_id = s.player_id) / COUNT(*)    AS pct
FROM guesses g
JOIN ballots b     ON b.id = g.ballot_id
JOIN submissions s ON s.id = g.submission_id
WHERE b.round_id = :round
GROUP BY s.player_id
ORDER BY pct DESC;
```

### 9.2 Cumulative (per season, or all time)

- **Leaderboard:** total points, rounds played, average per round.
- **Honours:** number of times each player has won Best Song, Best Theme Fit, Overall and song of the season; trendsetter total.
- **Guessing:** each player's percentage, and how often their songs are guessed.
- **Guess matrix:** "how often does *A* correctly guess *B*'s songs" as a plain HTML table (heatmap by CSS).
- **Guessing by round:** each player's percentage in every round.
- **Bonus tracks:** who has played theirs and the points it won; who hasn't yet.
- **Points over time:** inline server-rendered SVG (`web/chart.go`), no JS chart library.

`internal/stats` exposes functions like `MonthSummary(roundID)` and `ClubStats(clubID)` that return view-model structs; templates only render.

## 10. Lifecycle Service (`internal/rounds`)

```go
type Service interface {
    // Admin
    StartRound(ctx, clubID, month string) (Round, error)   // picks a picker, or starts the final
    SetSongKey(ctx, roundID, submissionID, key string) error // review only
    SetQuotes(ctx, roundID, []QuoteInput) error            // review only; validates winners
    Publish(ctx, roundID) error                            // review -> closed

    // Players
    SetTheme(ctx, roundID, pickerID, theme string) error // -> submitting
    SuggestLinks(ctx, artist, title string) ([]Match, error) // read-only, no DB writes
    SubmitSong(ctx, roundID, playerID, Song) error  // Song carries a LinkChoice (matched or manual); validates the URL
    SaveBallot(ctx, roundID, voterID, BallotInput) error

}
```

- Entering `voting` assigns a random `position` to each submission, stable for the round but not guessable.
- `Publish` sets `phase='closed'` and `closed_at`; the scores follow (§7). It refuses to run if there are no featured quotes for a winning category *unless* the admin explicitly confirms (so results aren't published half-curated by accident).
- Advancing (`store.Rounds.AdvancePhases`) is one `UPDATE` across all clubs; it takes an injected clock (`now`) for testing.

## 11. Edge Cases

- **Player misses the submission deadline:** has no song, still votes. Their guess set covers all submitters (§6.1).
- **Player misses voting:** earns no voting-derived points from *their* ballot, but their song still receives votes and points.
- **Tied winners:** every tied song wins and appears as a joint winner; quotes can be picked for each.
- **Zero votes in a category:** no winner.
- **Trendsetter ties on timestamp:** earliest `submitted_at`, then lowest `id`.
- **Three+ identical songs:** the first submitter gets one point per *other* entry (so 2 points for 3 total).
- **Players joining/leaving:** `active` flag plus deriving a round's participants from its submissions and ballots rather than the live player list, so history is stable.
- **Picker unavailable:** an admin sets the theme for them.
- **No favourites all season:** the final has nothing to vote on, so it goes straight to review; publishing it still ends the season.
- **One player owns every finalist:** they can't vote, and the final doesn't wait for them.
- **Admin edits `song_key` after publish:** scores update straight away.
- **No provider configured, API down, or quota exhausted:** the form shows only the manual URL input; submitting always works.
- **No good match:** the player chooses "none of these" and pastes a URL.
- **Wrong match confirmed by mistake:** the player must ask the admin to delete their submission so they can submit again.
- **Pasted URL doesn't match the typed artist/title:** accepted as-is. It is not fetched or verified.
- **Same song matched under different IDs** (e.g. an album track and a music-video upload): artist+title normalisation usually still groups them; otherwise the admin merges the `song_key` during review.

## 12. Deployment

### Dockerfile

The `Dockerfile` puts the app on distroless, with `yt-dlp` and QuickJS, which `yt-dlp` uses for YouTube. Each uncached build takes the latest `yt-dlp`, as YouTube often breaks old ones: if downloads start failing, rebuild.

Distroless has no shell or `curl`; use `musiclub healthcheck` (a tiny subcommand that GETs `/healthz`) for Docker's `HEALTHCHECK`. Run one-off commands with `docker exec <ctr> /musiclub club add ...`.

### Configuration (env vars)

| Var | Default | Purpose |
|---|---|---|
| `PORT` | `8080` | Listen port |
| `DB_PATH` | `/data/club.db` | SQLite file (mount a volume!) |
| `COOKIE_SECRET` | (required) | Signs the "who am I" cookie |
| `TIMEZONE` | `Europe/London` | Deadlines are interpreted in this zone |
| `YTMUSIC_HEADERS_JSON` | (unset) | Enables YouTube Music link matching: the contents of `ytmusic_headers.json` (§5.5). Secret. |
| `LINK_CACHE_TTL` | `168h` | How long provider search responses are cached |
| `YTDLP_PATH` | (unset) | Enables audio downloads: the `yt-dlp` program (§5.6). The Docker image sets it; set it empty to turn downloads off. |

Link matching is enabled only when the headers are present, and the container needs outbound HTTPS for it. Pass keys via env vars or Docker secrets, never bake them into the image.

Window lengths (`submission_days`, `voting_days`) live on the `clubs` row, so each group can differ.

### Backups

The whole state is one file. Simplest: a host cron running `sqlite3 club.db ".backup /backups/club-$(date +%F).db"`, or Litestream later for continuous replication.

## 13. Assumptions to Confirm

These are my interpretations of the rules; each is a small, local change if wrong.

1. **Own-song votes:** a player cannot vote for their own song in either category.
2. **Category wins** earn no points.
3. **Overall:** a round's "most votes overall" combines both categories. A player's *overall wins* are different: their wins in either category.
4. **Duplicates in voting:** duplicate songs appear as separate entries and are voted on and scored independently; each entry's submitter gets the votes cast for it.
5. **Featured quotes:** taken from the voters' comments on the winning songs (the favourite comment for the Best Song winner, the best-fit comment for the Best Theme winner). If you meant the submitter's own `note` as well, it is trivial to offer it as another candidate in the picker.
6. **`review` phase:** introduced so the admin can curate quotes and fix duplicates *before* the reveal. Results stay hidden until the admin publishes.
7. **Duplicate detection** keys on normalised artist + title (not URL), with an admin override.
8. **YouTube Music:** since no official API exists, matching uses the unofficial `ytmusicapi` client (§5.5). It can break without notice; if it does, submitting by pasted link still works.
9. **Other services** (Spotify, Qobuz, ...) are not matched; their pasted links are classified but never searched.
10. **Matched metadata overwrites what the player typed** (artist/title), which improves duplicate detection. Manual URLs keep the player's own text.
11. **Manual URLs** may point anywhere (Bandcamp, SoundCloud, ...) and are never fetched or verified.
12. **One link per song:** the one the player confirmed or pasted.

## 14. Testing Strategy

- **Scoring and rules:** tests against in-memory SQLite (`store/scores_test.go`, `store/rules_test.go`); the most valuable tests in the project. They cover ties, zero votes, duplicates, every phase transition and every refusal.
- **`songkey`:** table of equivalent/non-equivalent titles (`feat.`, remasters, punctuation, accents).
- **`linkresolver`:** the resolver is tested with a fake `Provider` (cache hit and expiry, the two-result cap, errors not cached, no provider); the YouTube Music client's result mapping and header normalisation are pure functions tested directly; URL validation covers scheme, `javascript:` rejection and tracking params. Handlers are tested with a fake `Provider`, so no test touches the network.
- **`rounds`:** phase-transition tests with an injected clock against in-memory SQLite, including the full-assignment validator and the review→publish flow.
- **`store`:** integration tests on `:memory:` SQLite with migrations applied; include a **two-club test** asserting no data leaks between clubs.
- **`web`:** a few `httptest` smoke tests per route (renders, rejects wrong-phase writes, hides results before `closed`, rejects non-admins).

## 15. Suggested Build Order

1. Skeleton: `main.go`, config, DB open + migrations, `/healthz`, Dockerfile, `club add` command.
2. Club middleware, `/c/{club}` routing, `whoami` cookie, admin player management.
3. Admin kickoff, picker selection, theme form.
4. Submission form (manual URL only at first, with `songkey` and URL validation) and the submitting-phase page.
5. `Tick` and the scheduler (`submitting → voting → review`).
6. Ballot form with guess assignment (HTMX disabling of used players).
7. Scoring + tests, then admin review page, quote picker and `Publish`.
8. Results page, then monthly and cumulative stats.
9. Link matching (can ship independently, since the manual-URL form already works): `linkresolver` with the YouTube Music provider, candidate-card fragment, "paste my own URL" fallback and `link_cache`.
10. Polish: countdowns, polling fragments, empty states.
11. Later: more link providers (Spotify, Qobuz), real auth, embedded players, notifications (email/webhook when a phase opens), a site-admin page for creating clubs.
