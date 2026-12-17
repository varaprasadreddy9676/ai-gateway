// Package forecast is a consumer-side example for #55: backtest weekly demand forecasts with rolling
// origins, using only data known at each forecast date, and report error by horizon against baselines.
// The simpler model is kept and shown whenever it wins. Series too short to forecast (cold start) and
// all-zero recent series are reported separately instead of being averaged into the error.
package forecast

import (
	"math"
	"sort"
)

type Point struct {
	Week   int // index, 0-based
	Volume float64
}

// Event is a dated business event known in advance (e.g. a promotion); only events whose KnownAt week
// is on or before the forecast origin may be used.
type Event struct {
	KnownAt int
	Week    int
	Uplift  float64 // multiplicative effect claimed for that week, e.g. 0.3 = +30%
}

type Forecast struct {
	Point, Lo, Hi float64
}

type Model func(train []float64, season, horizon int, events []Event, originWeek int) (Forecast, bool)

const z80 = 1.2816

// SeasonalNaive: the value one season before the target week.
func SeasonalNaive(train []float64, season, h int, _ []Event, _ int) (Forecast, bool) {
	n := len(train)
	if n < season {
		return Forecast{}, false
	}
	idx := n - season + ((h - 1) % season)
	p := train[idx]
	// interval from in-sample seasonal-naive errors
	var errs []float64
	for i := season; i < n; i++ {
		errs = append(errs, train[i]-train[i-season])
	}
	s := sd(errs)
	return Forecast{p, p - z80*s, p + z80*s}, true
}

// SeasonalMean: the average of all earlier values at the same seasonal phase. Needs two full seasons.
func SeasonalMean(train []float64, season, h int, _ []Event, _ int) (Forecast, bool) {
	n := len(train)
	if n < 2*season {
		return Forecast{}, false
	}
	phase := (n + h - 1) % season
	mean := func(upto int) (float64, bool) {
		sum, c := 0.0, 0
		for i := phase; i < upto; i += season {
			sum += train[i]
			c++
		}
		return sum / float64(c), c > 0
	}
	p, _ := mean(n)
	var errs []float64
	for t := 2 * season; t < n; t++ { // in-sample one-step errors of the same rule
		sum, c := 0.0, 0
		for i := t % season; i < t; i += season {
			sum += train[i]
			c++
		}
		errs = append(errs, train[t]-sum/float64(c))
	}
	s := sd(errs)
	return Forecast{p, p - z80*s, p + z80*s}, true
}

// EventAdjusted is SeasonalMean scaled by the uplift of events known by the origin for the target week.
// It is scored as its own arm; adjustments never replace the statistical forecast silently.
func EventAdjusted(train []float64, season, h int, events []Event, origin int) (Forecast, bool) {
	f, ok := SeasonalMean(train, season, h, nil, origin)
	if !ok {
		return f, false
	}
	target := origin + h - 1
	for _, e := range events {
		if e.KnownAt <= origin && e.Week == target {
			f.Point *= 1 + e.Uplift
			f.Lo *= 1 + e.Uplift
			f.Hi *= 1 + e.Uplift
		}
	}
	return f, true
}

func sd(x []float64) float64 {
	if len(x) < 2 {
		return 0
	}
	m := 0.0
	for _, v := range x {
		m += v
	}
	m /= float64(len(x))
	ss := 0.0
	for _, v := range x {
		ss += (v - m) * (v - m)
	}
	return math.Sqrt(ss / float64(len(x)-1))
}

type HorizonStats struct {
	Horizon  int     `json:"horizon"`
	N        int     `json:"n"`
	MAE      float64 `json:"mae"`
	Bias     float64 `json:"bias"` // mean(forecast - actual)
	Coverage float64 `json:"interval_coverage_80"`
}

type Result struct {
	Model   string         `json:"model"`
	ByHoriz []HorizonStats `json:"by_horizon"`
}

type Report struct {
	Results   []Result       `json:"results"`
	Winner    map[int]string `json:"lowest_mae_by_horizon"`
	ColdStart []string       `json:"cold_start_series"`
	ZeroVol   []string       `json:"zero_volume_series"`
	Evaluated []string       `json:"evaluated_series"`
	NotScored string         `json:"explanations"`
}

// Prediction is one forecast, exposed so tests can prove nothing after the origin influenced it.
type Prediction struct {
	Origin, Horizon int
	F               Forecast
}

// Predict makes the forecast at origin using ONLY series[:origin] and events known by then.
func Predict(m Model, series []float64, season, origin, h int, events []Event) (Forecast, bool) {
	train := append([]float64(nil), series[:origin]...)
	var known []Event
	for _, e := range events {
		if e.KnownAt <= origin {
			known = append(known, e)
		}
	}
	return m(train, season, h, known, origin)
}

// Backtest runs rolling origins from minOrigin up to the last point that still has an actual for horizon 1.
func Backtest(all map[string][]float64, events []Event, season, maxH int, models map[string]Model) Report {
	rep := Report{Winner: map[int]string{}, NotScored: "explanation correctness is not scored here: it needs a narrative and an independent check of each stated reason against the data"}
	type acc struct {
		abs, bias, cov float64
		n              int
	}
	agg := map[string]map[int]*acc{}
	var names []string
	for n := range models {
		names = append(names, n)
		agg[n] = map[int]*acc{}
	}
	sort.Strings(names)
	var series []string
	for k := range all {
		series = append(series, k)
	}
	sort.Strings(series)
	for _, name := range series {
		s := all[name]
		if len(s) < 2*season+1 {
			rep.ColdStart = append(rep.ColdStart, name)
			continue
		}
		zero := true
		for _, v := range s[len(s)-season:] {
			if v != 0 {
				zero = false
			}
		}
		if zero {
			rep.ZeroVol = append(rep.ZeroVol, name)
			continue
		}
		rep.Evaluated = append(rep.Evaluated, name)
		for origin := 2 * season; origin < len(s); origin++ {
			for h := 1; h <= maxH && origin+h-1 < len(s); h++ {
				actual := s[origin+h-1]
				for _, mn := range names {
					f, ok := Predict(models[mn], s, season, origin, h, events)
					if !ok {
						continue
					}
					a := agg[mn][h]
					if a == nil {
						a = &acc{}
						agg[mn][h] = a
					}
					a.n++
					a.abs += math.Abs(f.Point - actual)
					a.bias += f.Point - actual
					if actual >= f.Lo && actual <= f.Hi {
						a.cov++
					}
				}
			}
		}
	}
	best := map[int]float64{}
	for _, mn := range names {
		r := Result{Model: mn}
		for h := 1; h <= maxH; h++ {
			a := agg[mn][h]
			if a == nil || a.n == 0 {
				continue
			}
			hs := HorizonStats{h, a.n, a.abs / float64(a.n), a.bias / float64(a.n), a.cov / float64(a.n)}
			r.ByHoriz = append(r.ByHoriz, hs)
			if b, ok := best[h]; !ok || hs.MAE < b {
				best[h], rep.Winner[h] = hs.MAE, mn // ties keep the earlier (alphabetical) model: the simpler name list is the caller's choice
			}
		}
		rep.Results = append(rep.Results, r)
	}
	return rep
}
