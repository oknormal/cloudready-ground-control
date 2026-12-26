package computer

import (
	"math"
	"time"
)

// Load is how busy the processors were lately. It puts what was measured together.
type Load struct {
	// Of is how far back it goes.
	Of     time.Duration
	pieces []piece
}

type piece struct {
	began, ended time.Time // by the clock on the wall, which goes on while the computer sleeps
	percent      float64
}

// late is how much longer than planned something can take to be measured. After more than that, the computer slept, or was set to another time.
const late = 5 * time.Second

// Add takes what was measured from began until ended, which should have taken that long. It says whether that counts. When it doesn't, what was before that
// doesn't either: it is from before the computer slept.
func (l *Load) Add(began, ended time.Time, over time.Duration, percent float64) bool {
	p := piece{began.Round(0), ended.Round(0), percent}
	took := p.ended.Sub(p.began)
	if took <= 0 || took > over+late || !(percent >= 0 && percent <= 100) {
		l.pieces = nil
		return false
	}
	if n := len(l.pieces); n > 0 {
		if gap := p.began.Sub(l.pieces[n-1].ended); gap < -late || gap > late {
			l.pieces = nil
		}
	}
	l.pieces = append(l.pieces, p)
	for len(l.pieces) > 1 && p.ended.Sub(l.pieces[1].began) >= l.Of {
		l.pieces = l.pieces[1:]
	}
	return true
}

// Mean gives a whole number from 0 to 100, when anything was measured.
func (l *Load) Mean() (percent int, ok bool) {
	sum, all := 0.0, 0.0
	for _, p := range l.pieces {
		took := p.ended.Sub(p.began).Seconds()
		sum, all = sum+p.percent*took, all+took
	}
	if all == 0 {
		return 0, false
	}
	return int(math.Round(sum / all)), true
}
