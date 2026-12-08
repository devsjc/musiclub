-- The round state machine and the rules that depend on it. The RAISE messages
-- are codes that store.ruleError (internal/store/errors.go) turns into Go errors.

-- theme_pending -> submitting -> voting -> review -> closed, one step at a time.
-- A final starts at voting.
CREATE TRIGGER rounds_start BEFORE INSERT ON rounds
WHEN NEW.phase <> iif(NEW.is_final, 'voting', 'theme_pending')
BEGIN SELECT RAISE(ABORT, 'wrong_phase'); END;

CREATE TRIGGER rounds_transition BEFORE UPDATE OF phase ON rounds
WHEN OLD.phase <> NEW.phase AND (OLD.phase, NEW.phase) NOT IN (VALUES
    ('theme_pending', 'submitting'),
    ('submitting',    'voting'),
    ('voting',        'review'),
    ('review',        'closed'))
BEGIN SELECT RAISE(ABORT, 'wrong_phase'); END;

-- What a round is, and who picks its theme, never changes.
CREATE TRIGGER rounds_fixed BEFORE UPDATE OF club_id, season_id, is_final, picker_id ON rounds
BEGIN SELECT RAISE(ABORT, 'wrong_phase'); END;

-- Seasons: each club starts with one. A final needs every active player to have
-- picked a theme. Closing the final closes the season and opens the next.
CREATE TRIGGER clubs_first_season AFTER INSERT ON clubs
BEGIN INSERT INTO seasons (club_id) VALUES (NEW.id); END;

CREATE TRIGGER rounds_season BEFORE INSERT ON rounds
BEGIN
    SELECT RAISE(ABORT, 'wrong_phase')     FROM seasons WHERE id = NEW.season_id AND closed_at IS NOT NULL;
    SELECT RAISE(ABORT, 'inactive_player') FROM players WHERE id = NEW.picker_id AND NOT active;
    SELECT RAISE(ABORT, 'season_incomplete')
     WHERE NEW.is_final
       AND (EXISTS (SELECT 1 FROM still_to_pick WHERE season_id = NEW.season_id)
            OR NOT EXISTS (SELECT 1 FROM rounds WHERE season_id = NEW.season_id));
END;

CREATE TRIGGER seasons_close BEFORE UPDATE ON seasons
WHEN OLD.closed_at IS NOT NULL
  OR NOT EXISTS (SELECT 1 FROM rounds WHERE season_id = OLD.id AND is_final AND phase = 'closed')
BEGIN SELECT RAISE(ABORT, 'wrong_phase'); END;

CREATE TRIGGER rounds_final_closed AFTER UPDATE OF phase ON rounds
WHEN NEW.is_final AND OLD.phase <> 'closed' AND NEW.phase = 'closed'
BEGIN
    UPDATE seasons SET closed_at = NEW.closed_at WHERE id = NEW.season_id;
    INSERT INTO seasons (club_id, number) SELECT club_id, number + 1 FROM seasons WHERE id = NEW.season_id;
END;

-- Opening voting shuffles the songs, so their order doesn't give away who sent them.
CREATE TRIGGER rounds_shuffle AFTER UPDATE OF phase ON rounds
WHEN OLD.phase = 'submitting' AND NEW.phase = 'voting'
BEGIN
    UPDATE submissions SET position = shuffled.position
      FROM (SELECT id, ROW_NUMBER() OVER (ORDER BY random()) AS position
              FROM submissions WHERE round_id = NEW.id) AS shuffled
     WHERE submissions.id = shuffled.id;
END;

-- Songs arrive only while submitting, before the deadline, from active players.
CREATE TRIGGER submissions_insert BEFORE INSERT ON submissions
BEGIN
    SELECT RAISE(ABORT, 'wrong_phase')     FROM rounds  WHERE id = NEW.round_id AND phase <> 'submitting';
    SELECT RAISE(ABORT, 'deadline_passed') FROM rounds  WHERE id = NEW.round_id AND submissions_due_at <= NEW.submitted_at;
    SELECT RAISE(ABORT, 'inactive_player') FROM players WHERE id = NEW.player_id AND NOT active;
END;

-- After voting the songs are history. (During voting, foreign keys protect any
-- song that is on a ballot.)
CREATE TRIGGER submissions_delete BEFORE DELETE ON submissions
BEGIN
    SELECT RAISE(ABORT, 'wrong_phase') FROM rounds WHERE id = OLD.round_id AND phase NOT IN ('submitting','voting');
END;

CREATE TRIGGER submissions_song_key BEFORE UPDATE OF song_key ON submissions
BEGIN
    SELECT RAISE(ABORT, 'wrong_phase') FROM rounds WHERE id = NEW.round_id AND phase NOT IN ('review','closed');
END;

-- Ballots arrive only while voting, before the deadline, from active players,
-- and never for the voter's own song.
CREATE TRIGGER ballots_insert BEFORE INSERT ON ballots
BEGIN
    SELECT RAISE(ABORT, 'wrong_phase')     FROM rounds  WHERE id = NEW.round_id AND phase <> 'voting';
    SELECT RAISE(ABORT, 'deadline_passed') FROM rounds  WHERE id = NEW.round_id AND voting_due_at <= NEW.submitted_at;
    SELECT RAISE(ABORT, 'inactive_player') FROM players WHERE id = NEW.voter_id AND NOT active;
    SELECT RAISE(ABORT, 'own_song')        FROM submissions
     WHERE id IN (NEW.favorite_submission_id, NEW.best_fit_submission_id) AND player_id = NEW.voter_id;
END;

-- The vote in a final: as for ballots, and only for songs in it.
CREATE TRIGGER final_votes_insert BEFORE INSERT ON final_votes
BEGIN
    SELECT RAISE(ABORT, 'wrong_phase')     FROM rounds  WHERE id = NEW.round_id AND NOT (is_final AND phase = 'voting');
    SELECT RAISE(ABORT, 'deadline_passed') FROM rounds  WHERE id = NEW.round_id AND voting_due_at <= NEW.submitted_at;
    SELECT RAISE(ABORT, 'inactive_player') FROM players WHERE id = NEW.voter_id AND NOT active;
    SELECT RAISE(ABORT, 'not_a_finalist')
     WHERE NOT EXISTS (SELECT 1 FROM finalists WHERE round_id = NEW.round_id AND submission_id = NEW.submission_id);
    SELECT RAISE(ABORT, 'own_song')        FROM submissions WHERE id = NEW.submission_id AND player_id = NEW.voter_id;
END;

-- Nobody guesses their own song, themselves, or a player without a song. They can
-- guess a player once among the main songs and once among the bonus tracks.
CREATE TRIGGER guesses_insert BEFORE INSERT ON guesses
BEGIN
    SELECT RAISE(ABORT, 'own_guess')
      FROM ballots b JOIN submissions s ON s.id = NEW.submission_id
     WHERE b.id = NEW.ballot_id AND b.voter_id IN (s.player_id, NEW.guessed_player_id);
    SELECT RAISE(ABORT, 'not_a_submitter')
     WHERE NOT EXISTS (SELECT 1 FROM submissions WHERE round_id = NEW.round_id AND player_id = NEW.guessed_player_id);
    SELECT RAISE(ABORT, 'guessed_twice')
      FROM guesses g JOIN submissions s ON s.id = g.submission_id
     WHERE g.ballot_id = NEW.ballot_id AND g.guessed_player_id = NEW.guessed_player_id
       AND s.is_bonus = (SELECT is_bonus FROM submissions WHERE id = NEW.submission_id);
END;

-- A ballot is cast whole, with a guess for every song but the voter's own. (Other
-- triggers and foreign keys check that the guesses are valid.)
CREATE TRIGGER cast_ballots_insert INSTEAD OF INSERT ON cast_ballots
BEGIN
    INSERT INTO ballots (club_id, round_id, voter_id, favorite_submission_id, favorite_comment,
                         best_fit_submission_id, best_fit_comment, submitted_at)
    VALUES (NEW.club_id, NEW.round_id, NEW.voter_id, NEW.favorite_submission_id, NEW.favorite_comment,
            NEW.best_fit_submission_id, NEW.best_fit_comment, NEW.submitted_at);

    INSERT INTO guesses (ballot_id, round_id, submission_id, guessed_player_id)
    SELECT b.id, b.round_id, CAST(g.key AS INTEGER), g.value
      FROM ballots b, json_each(NEW.guesses) g
     WHERE b.round_id = NEW.round_id AND b.voter_id = NEW.voter_id;

    SELECT RAISE(ABORT, 'missing_guess')
     WHERE EXISTS (SELECT 1 FROM submissions s
                    WHERE s.round_id = NEW.round_id AND s.player_id <> NEW.voter_id
                      AND NOT EXISTS (SELECT 1 FROM guesses g JOIN ballots b ON b.id = g.ballot_id
                                       WHERE g.submission_id = s.id AND b.voter_id = NEW.voter_id));
END;

-- Quotes are curated in review, and only for a song in a category it won.
CREATE TRIGGER quotes_insert BEFORE INSERT ON featured_quotes
BEGIN
    SELECT RAISE(ABORT, 'wrong_phase') FROM rounds WHERE id = NEW.round_id AND phase <> 'review';
    SELECT RAISE(ABORT, 'not_a_winner')
     WHERE NOT EXISTS (SELECT 1 FROM winners w WHERE w.round_id = NEW.round_id
                          AND w.category = NEW.category AND w.submission_id = NEW.submission_id);
END;

CREATE TRIGGER quotes_delete BEFORE DELETE ON featured_quotes
BEGIN
    SELECT RAISE(ABORT, 'wrong_phase') FROM rounds WHERE id = OLD.round_id AND phase <> 'review';
END;

-- A club keeps at least one active admin.
CREATE TRIGGER players_last_admin BEFORE UPDATE OF active, is_admin ON players
WHEN OLD.active AND OLD.is_admin AND NOT (NEW.active AND NEW.is_admin)
BEGIN
    SELECT RAISE(ABORT, 'last_admin')
     WHERE NOT EXISTS (SELECT 1 FROM players WHERE club_id = OLD.club_id AND id <> OLD.id AND active AND is_admin);
END;
