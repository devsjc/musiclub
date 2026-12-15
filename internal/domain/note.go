package domain

// NoteSections are the parts of a round's results page that can carry an
// admin's note, in page order.
var NoteSections = []string{"intro", "winners", "songs", "points", "guesses"}

// MaxNoteLength is the longest a note can be, in characters.
const MaxNoteLength = 2000
