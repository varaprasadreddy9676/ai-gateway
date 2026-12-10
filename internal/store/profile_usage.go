package store

import (
	"context"
	"time"
)

// ProfileUsage is one profile's activity in a time range, used to tell an application's
// intelligence steps apart (query rewrite, rerank, answer, judge, and so on).
type ProfileUsage struct {
	Profile           string  `json:"profile"`
	Requests          int64   `json:"requests"`
	Failures          int64   `json:"failures"`
	SuccessRate       float64 `json:"success_rate"`
	AvgDurationMS     float64 `json:"avg_duration_ms"`
	P50DurationMS     float64 `json:"p50_duration_ms"`
	P95DurationMS     float64 `json:"p95_duration_ms"`
	InputTokens       int64   `json:"input_tokens"`
	OutputTokens      int64   `json:"output_tokens"`
	CachedReadTokens  int64   `json:"cached_read_tokens"`
	CachedWriteTokens int64   `json:"cached_write_tokens"`
	CostUSD           float64 `json:"cost_usd"`
}

// ProfileUsage aggregates requests by profile between from and to, most active first.
func (s *Store) ProfileUsage(ctx context.Context, f UsageFilter, from, to time.Time) ([]ProfileUsage, error) {
	rows, err := s.DB.Query(ctx, `SELECT profile,
			count(*),
			count(*) FILTER (WHERE status <> 'succeeded'),
			COALESCE(avg(duration_ms),0),
			COALESCE(percentile_cont(0.5) WITHIN GROUP (ORDER BY duration_ms),0),
			COALESCE(percentile_cont(0.95) WITHIN GROUP (ORDER BY duration_ms),0),
			COALESCE(sum(input_tokens),0),
			COALESCE(sum(output_tokens),0),
			COALESCE(sum(cached_read_tokens),0),
			COALESCE(sum(cached_write_tokens),0),
			COALESCE(sum(cost_usd),0)
		FROM requests
		WHERE started_at >= $1 AND started_at < $2
		  AND ($3 = '' OR application_id = $3)
		  AND ($4 = '' OR engine = $4)
		GROUP BY profile
		ORDER BY count(*) DESC, profile`, from, to, f.Application, f.Engine)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ProfileUsage{}
	for rows.Next() {
		var v ProfileUsage
		if err := rows.Scan(&v.Profile, &v.Requests, &v.Failures, &v.AvgDurationMS, &v.P50DurationMS,
			&v.P95DurationMS, &v.InputTokens, &v.OutputTokens, &v.CachedReadTokens,
			&v.CachedWriteTokens, &v.CostUSD); err != nil {
			return nil, err
		}
		if v.Requests > 0 {
			v.SuccessRate = float64(v.Requests-v.Failures) / float64(v.Requests)
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
