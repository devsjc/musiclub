-- Scores and statistics are derived, never stored.
--
-- votes and winners cover rounds in any phase (the review page needs them), so
-- they must not reach players before a round closes. score_events, guess_results
-- and player_totals only cover closed rounds.

-- One row per vote: each ballot casts one in each category.
CREATE VIEW votes AS
    SELECT round_id, id AS ballot_id, 'favorite' AS category,
           favorite_submission_id AS submission_id, favorite_comment AS comment
      FROM ballots
    UNION ALL
    SELECT round_id, id, 'best_fit', best_fit_submission_id, best_fit_comment
      FROM ballots;

-- The most-voted song(s) per round and category. Ties all win; a category
-- without votes has no winner. 'overall' combines both categories.
CREATE VIEW winners AS
    SELECT round_id, category, submission_id, votes
      FROM (SELECT round_id, category, submission_id, COUNT(*) AS votes,
                   RANK() OVER (PARTITION BY round_id, category ORDER BY COUNT(*) DESC) AS place
              FROM (SELECT round_id, category, submission_id FROM votes
                    UNION ALL
                    SELECT round_id, 'overall', submission_id FROM votes)
             GROUP BY round_id, category, submission_id)
     WHERE place = 1;

-- THE SCORING RULES. One row per thing that earned player_id points.
CREATE VIEW score_events AS
    SELECT e.*
      FROM (
        -- Each vote for your song: +1.
        SELECT v.round_id, s.player_id, v.category || '_vote' AS kind, 1 AS points, s.id AS submission_id
          FROM votes v JOIN submissions s ON s.id = v.submission_id
        UNION ALL
        -- Winning a category: +1. Winning overall is an honour only.
        SELECT w.round_id, s.player_id, w.category || '_winner', w.category <> 'overall', s.id
          FROM winners w JOIN submissions s ON s.id = w.submission_id
        UNION ALL
        -- Trendsetter: the first to submit a song gets +1 per other player who did.
        SELECT round_id, first_player_id, 'trendsetter', 1, id
          FROM (SELECT round_id, id,
                       FIRST_VALUE(player_id) OVER same_song AS first_player_id,
                       ROW_NUMBER()           OVER same_song AS nth
                  FROM submissions
                WINDOW same_song AS (PARTITION BY round_id, song_key ORDER BY submitted_at, id))
         WHERE nth > 1
      ) e
      JOIN rounds r ON r.id = e.round_id AND r.phase = 'closed';

-- Every guess in a closed round and whether it was right.
CREATE VIEW guess_results AS
    SELECT r.club_id, r.id AS round_id, b.voter_id AS guesser_id, s.player_id AS submitter_id,
           g.guessed_player_id = s.player_id AS correct
      FROM guesses g
      JOIN ballots b     ON b.id = g.ballot_id
      JOIN submissions s ON s.id = g.submission_id
      JOIN rounds r      ON r.id = g.round_id AND r.phase = 'closed';

-- Each player's all-time totals over closed rounds.
CREATE VIEW player_totals AS
    SELECT p.club_id, p.id AS player_id, p.name,
           COALESCE(SUM(e.points), 0)                     AS total_points,
           (SELECT COUNT(*) FROM submissions s JOIN rounds r ON r.id = s.round_id
             WHERE s.player_id = p.id AND r.phase = 'closed') AS rounds_played,
           COUNT(*) FILTER (WHERE e.kind = 'favorite_winner') AS favorite_wins,
           COUNT(*) FILTER (WHERE e.kind = 'best_fit_winner') AS best_fit_wins,
           COUNT(*) FILTER (WHERE e.kind = 'overall_winner')  AS overall_wins,
           COUNT(*) FILTER (WHERE e.kind = 'trendsetter')     AS trendsetter
      FROM players p
      LEFT JOIN score_events e ON e.player_id = p.id
     GROUP BY p.id;

-- Who has done what the round's current phase asks for: submitted or voted.
-- Retired players appear only if they did so before retiring.
CREATE VIEW checklist AS
    SELECT *
      FROM (SELECT r.id AS round_id, p.id AS player_id, p.name, p.active,
                   CASE r.phase
                     WHEN 'submitting' THEN EXISTS (SELECT 1 FROM submissions WHERE round_id = r.id AND player_id = p.id)
                     ELSE                   EXISTS (SELECT 1 FROM ballots     WHERE round_id = r.id AND voter_id  = p.id)
                   END AS done
              FROM rounds r JOIN players p ON p.club_id = r.club_id
             WHERE r.phase IN ('submitting','voting'))
     WHERE active OR done;
