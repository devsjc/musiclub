package web

import (
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"

	"musiclub/internal/store"
)

func TestRefusalsShowTheirOwnMessageOrTheErrors(t *testing.T) {
	st, msg, ok := submitRefusals.match(store.ErrDeadlinePassed)
	require.True(t, ok)
	require.Equal(t, 409, st)
	require.Equal(t, "Submissions aren't open for this round.", msg)

	// An empty message shows the error's own text, however it was wrapped.
	wrapped := fmt.Errorf("while voting: %w", store.ErrInvalidBallot)
	st, msg, ok = ballotRefusals.match(wrapped)
	require.True(t, ok)
	require.Equal(t, 422, st)
	require.Equal(t, wrapped.Error(), msg)

	_, _, ok = submitRefusals.match(errors.New("disk on fire"))
	require.False(t, ok, "unlisted errors are server errors")
}
