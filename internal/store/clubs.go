// Package store holds all SQL. Functions touching club data take a clubID.
package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"musiclub/internal/db"
	"musiclub/internal/domain"
)

var (
	ErrNotFound     = errors.New("not found")
	ErrInvalidSlug  = errors.New("slug must be lowercase letters, digits and hyphens, e.g. friday-friends")
	ErrNameRequired = errors.New("club name is required")
	ErrNameTooLong  = fmt.Errorf("club name must be at most %d characters", maxClubName)
	slugPattern     = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
)

const maxClubName = 50

type Clubs struct{ db *sql.DB }

func NewClubs(db *sql.DB) *Clubs { return &Clubs{db: db} }

// NewSlug returns an unguessable slug: 128 random bits in hex. Anyone who knows
// a club's slug can use the club, so it doubles as the club's password.
func NewSlug() string {
	b := make([]byte, 16)
	rand.Read(b) // never fails
	return hex.EncodeToString(b)
}

// Create inserts a new club with the default window lengths. The name is
// stored in lower case.
func (s *Clubs) Create(ctx context.Context, slug, name string) (domain.Club, error) {
	name = strings.ToLower(strings.TrimSpace(name))
	if !slugPattern.MatchString(slug) {
		return domain.Club{}, ErrInvalidSlug
	}
	if name == "" {
		return domain.Club{}, ErrNameRequired
	}
	if utf8.RuneCountInString(name) > maxClubName {
		return domain.Club{}, ErrNameTooLong
	}

	res, err := s.db.ExecContext(ctx, `INSERT INTO clubs (slug, name) VALUES (?, ?)`, slug, name)
	if err != nil {
		return domain.Club{}, ruleError(err, nil)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return domain.Club{}, err
	}
	return s.get(ctx, `id = ?`, id)
}

// SetSlug changes a club's slug, so that links to the old one stop working.
func (s *Clubs) SetSlug(ctx context.Context, clubID int64, slug string) error {
	if !slugPattern.MatchString(slug) {
		return ErrInvalidSlug
	}
	_, err := s.db.ExecContext(ctx, `UPDATE clubs SET slug = ? WHERE id = ?`, slug, clubID)
	return ruleError(err, nil)
}

// BySlug returns the club with the given slug, or ErrNotFound.
func (s *Clubs) BySlug(ctx context.Context, slug string) (domain.Club, error) {
	return s.get(ctx, `slug = ?`, slug)
}

// List returns every club ordered by name. This is the one query that
// legitimately reads across clubs.
func (s *Clubs) List(ctx context.Context) ([]domain.Club, error) {
	return db.Query(ctx, s.db, scanClub,
		`SELECT id, slug, name, submission_days, voting_days, created_at FROM clubs ORDER BY name`)
}

func (s *Clubs) get(ctx context.Context, where string, arg any) (domain.Club, error) {
	return queryOne(ctx, s.db, scanClub,
		`SELECT id, slug, name, submission_days, voting_days, created_at FROM clubs WHERE `+where, arg)
}

func scanClub(r *sql.Rows, c *domain.Club) error {
	var created string
	err := r.Scan(&c.ID, &c.Slug, &c.Name, &c.SubmissionDays, &c.VotingDays, &created)
	if err != nil {
		return err
	}
	c.CreatedAt, err = parseTime(created)
	return err
}
