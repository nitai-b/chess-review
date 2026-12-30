package patterns

import (
	"testing"

	"github.com/nitai-b/chess-review/internal/review"
	"github.com/nitai-b/chess-review/internal/store"
)

func TestHanging(t *testing.T) {
	// Games of 30 moves; the first number is how many pieces were hung.
	run := func(hung ...int) Trend {
		var results []store.Result
		digests := map[int64]*Digest{}
		for i, n := range hung {
			d := &Digest{moves: make([]played, 30)}
			for k := range n {
				d.moves[k] = played{slip: true, move: review.Move{Explanation: review.Explanation{Cause: review.Hangs}}}
			}
			results = append(results, store.Result{ID: int64(i)}, store.Result{ID: int64(1000 + i)}) // the second is unreviewed
			digests[int64(i)] = d
		}
		return Hanging(results, digests)
	}
	games := func(n, hung int) []int {
		out := make([]int, n)
		for i := range out {
			out[i] = hung
		}
		return out
	}
	for want, hung := range map[string][]int{
		"":       games(39, 1),
		"same":   games(40, 1),
		"better": append(games(20, 0), games(30, 1)...),
		"worse":  append(games(20, 2), games(30, 1)...),
	} {
		if got := run(hung...); got.Change != want {
			t.Errorf("want %q, got %+v", want, got)
		}
	}
	if got := run(append(games(20, 2), games(30, 1)...)...); got.Recent != (Span{20, 600, 40}) || got.Before != (Span{30, 900, 30}) {
		t.Errorf("%+v", got)
	}
}
