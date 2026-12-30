package review

import (
	"math"

	"github.com/nitai-b/chess-review/internal/engine"
)

// winChance turns an engine score into the expected result (0 to 1) for the
// side it is scored for. The curve is Lichess's fit to real games.
func winChance(s engine.Score) float64 {
	if s.Mate != nil {
		if *s.Mate > 0 {
			return 1
		}
		return 0
	}
	return 1 / (1 + math.Exp(-0.00368208*float64(s.CP)))
}

// moveAccuracy scores one move out of 100 by how much win chance it gave up.
func moveAccuracy(before, after float64) float64 {
	if after >= before {
		return 100
	}
	a := 103.1668100711649*math.Exp(-0.04354415386753951*(before-after)*100) - 3.166924740191411 + 1
	return min(100, max(0, a))
}

// gameAccuracy follows Lichess: the average of a volatility-weighted mean and
// a harmonic mean, so sharp positions count for more and disasters are felt.
// wins holds White's win chance at every position, starting position included.
func gameAccuracy(wins []float64, whiteStarts bool) (white, black float64) {
	n := len(wins) - 1
	if n < 1 {
		return 0, 0
	}
	size := min(max(n/10, 2), 8)
	var sum, weight, inverse, count [2]float64
	for i := range n {
		start := max(0, i+2-size)
		w := min(12, max(0.5, stdev(wins[start:min(start+size, len(wins))])*100))
		before, after, side := wins[i], wins[i+1], 0
		if (i%2 == 0) != whiteStarts {
			before, after, side = 1-before, 1-after, 1
		}
		a := moveAccuracy(before, after)
		sum[side] += a * w
		weight[side] += w
		inverse[side] += 1 / max(a, 1)
		count[side]++
	}
	var out [2]float64
	for s := range out {
		if count[s] > 0 {
			out[s] = (sum[s]/weight[s] + count[s]/inverse[s]) / 2
		}
	}
	return out[0], out[1]
}

func stdev(v []float64) float64 {
	var mean, sq float64
	for _, x := range v {
		mean += x / float64(len(v))
	}
	for _, x := range v {
		sq += (x - mean) * (x - mean)
	}
	return math.Sqrt(sq / float64(len(v)))
}
