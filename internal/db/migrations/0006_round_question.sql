-- A bit of fun: the picker may set a question with the theme, and every player
-- may answer it with their song. It has no effect on scoring.
ALTER TABLE rounds ADD COLUMN question TEXT CHECK (length(question) BETWEEN 1 AND 100);
ALTER TABLE submissions ADD COLUMN answer TEXT CHECK (length(answer) BETWEEN 1 AND 200);

DROP VIEW round_details;
CREATE VIEW round_details AS
    SELECT r.id, r.club_id, r.month, n.number AS season, r.is_final, r.theme, r.phase,
           r.picker_id, p.name AS picker_name, r.closed_at,
           CASE r.phase WHEN 'submitting' THEN r.submissions_due_at
                        WHEN 'voting'     THEN r.voting_due_at END AS due_at,
           r.question
      FROM rounds r
      JOIN seasons n ON n.id = r.season_id
      LEFT JOIN players p ON p.id = r.picker_id;
