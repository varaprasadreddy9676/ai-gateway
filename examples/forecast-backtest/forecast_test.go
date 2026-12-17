package forecast

import (
	"math"
	"reflect"
	"testing"
)

const season = 4

// repeating pattern with a small deterministic wobble
func seasonal(n int) []float64 {
	base := []float64{100, 140, 90, 120}
	out := make([]float64, n)
	for i := range out {
		out[i] = base[i%season] + float64((i*7)%5) - 2
	}
	return out
}

var models = map[string]Model{"seasonal_naive": SeasonalNaive, "seasonal_mean": SeasonalMean, "event_adjusted": EventAdjusted}

func TestFutureDataAndEventsCannotChangeEarlierPredictions(t *testing.T) {
	s := seasonal(40)
	events := []Event{{KnownAt: 5, Week: 20, Uplift: 0.5}}
	var before []Forecast
	for origin := 12; origin < 30; origin++ {
		f, _ := Predict(EventAdjusted, s, season, origin, 2, events)
		before = append(before, f)
	}
	// corrupt everything after week 30 and add events announced after the cutoff
	s2 := append([]float64(nil), s...)
	for i := 30; i < len(s2); i++ {
		s2[i] = 99999
	}
	events2 := append(append([]Event(nil), events...), Event{KnownAt: 31, Week: 12, Uplift: 9}, Event{KnownAt: 35, Week: 15, Uplift: 9})
	var after []Forecast
	for origin := 12; origin < 30; origin++ {
		f, _ := Predict(EventAdjusted, s2, season, origin, 2, events2)
		after = append(after, f)
	}
	if !reflect.DeepEqual(before, after) {
		t.Fatal("information from after the cutoff changed an earlier prediction")
	}
	// an event known in time does change its target week, in its own arm only
	base, _ := Predict(SeasonalMean, s, season, 19, 2, events)
	adj, _ := Predict(EventAdjusted, s, season, 19, 2, events)
	if math.Abs(adj.Point-base.Point*1.5) > 1e-9 {
		t.Fatalf("known event not applied: %v vs %v", adj, base)
	}
}

func TestMetricsByHorizonAndSimpleModelIsKeptWhenItWins(t *testing.T) {
	// exactly repeating series with a level shift: seasonal naive adapts at once, the long-run mean lags
	shift := make([]float64, 48)
	for i := range shift {
		shift[i] = []float64{100, 140, 90, 120}[i%4]
		if i >= 24 {
			shift[i] += 60
		}
	}
	rep := Backtest(map[string][]float64{"shifted": shift}, nil, season, 3, models)
	if rep.Winner[1] != "seasonal_naive" {
		t.Fatalf("the simple model must be reported when it wins: %v", rep.Winner)
	}
	for _, r := range rep.Results {
		for _, h := range r.ByHoriz {
			if h.N == 0 || h.Coverage < 0 || h.Coverage > 1 || math.IsNaN(h.MAE) {
				t.Errorf("%s: %+v", r.Model, h)
			}
		}
	}
	// the statistical model wins on a stationary noisy series
	noisy := seasonal(60)
	rep2 := Backtest(map[string][]float64{"stable": noisy}, nil, season, 2, map[string]Model{"seasonal_naive": SeasonalNaive, "seasonal_mean": SeasonalMean})
	if rep2.Winner[1] != "seasonal_mean" {
		t.Fatalf("expected the seasonal mean to win on a stationary series: %v", rep2.Winner)
	}
	if rep.NotScored == "" {
		t.Error("explanation scoring must be called out as not done here")
	}
}

func TestColdStartAndZeroVolumeAreReportedSeparately(t *testing.T) {
	zero := make([]float64, 30)
	rep := Backtest(map[string][]float64{"new_product": {5, 9, 7}, "dead": zero, "ok": seasonal(40)}, nil, season, 2, models)
	if !reflect.DeepEqual(rep.ColdStart, []string{"new_product"}) || !reflect.DeepEqual(rep.ZeroVol, []string{"dead"}) || !reflect.DeepEqual(rep.Evaluated, []string{"ok"}) {
		t.Fatalf("%+v %+v %+v", rep.ColdStart, rep.ZeroVol, rep.Evaluated)
	}
	// they contribute no error rows
	for _, r := range rep.Results {
		if len(r.ByHoriz) == 0 {
			t.Errorf("%s has no rows for the evaluated series", r.Model)
		}
	}
}

func TestSeasonalNaiveBiasSignOnTrend(t *testing.T) {
	// a rising series: forecasts from one season ago are too low, so bias (forecast - actual) is negative
	s := make([]float64, 40)
	for i := range s {
		s[i] = 100 + float64(i)*5
	}
	rep := Backtest(map[string][]float64{"rising": s}, nil, season, 1, map[string]Model{"seasonal_naive": SeasonalNaive})
	if b := rep.Results[0].ByHoriz[0].Bias; b >= 0 || math.Abs(b+20) > 1e-9 {
		t.Fatalf("bias %v, want -20 (one season of trend)", b)
	}
}
