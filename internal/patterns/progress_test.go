package patterns

import (
	"testing"

	"github.com/nitai-b/chess-review/internal/review"
	"github.com/nitai-b/chess-review/internal/store"
)

func TestProgress(t *testing.T) {
	accuracy := 70.0
	move := func(c review.Class) played { return played{move: review.Move{Class: c}} }
	got := Progress([]store.Result{
		{ID: 2, EndTime: 20, Rating: 510, Rated: true, Accuracy: &accuracy},
		{ID: 1, EndTime: 10, Rating: 500},
	}, map[int64]*Digest{2: {moves: []played{move(review.Blunder), move(review.Mistake), move(review.Blunder)}}})
	if len(got) != 2 || got[0].ID != 1 || got[0].Accuracy != nil || got[0].Blunders != 0 {
		t.Fatalf("want the oldest game first, unreviewed: %+v", got)
	}
	if g := got[1]; g.Rating != 510 || !g.Rated || *g.Accuracy != 70 || g.Blunders != 2 {
		t.Errorf("%+v", g)
	}
	if got := Progress(nil, nil); got == nil {
		t.Error("no games must be an empty list, not null")
	}
}
