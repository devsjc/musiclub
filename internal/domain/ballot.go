package domain

// Ballot is a voter's choices for a round.
type Ballot struct {
	RoundID              int64
	VoterID              int64
	FavoriteSubmissionID int64
	FavoriteComment      string
	BestFitSubmissionID  int64
	BestFitComment       string
	Guesses              map[int64]int64 // submission ID to guessed player ID
}
