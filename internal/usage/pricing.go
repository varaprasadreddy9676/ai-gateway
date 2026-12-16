package usage

import (
	"context"
	"errors"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/varaprasadreddy9676/ai-gateway/internal/store"
)

const (
	CostBasisProviderReported = "provider_reported"
	CostBasisComputed         = "computed"
	CostBasisSubscription     = "subscription"
	CostBasisUnknown          = "unknown"

	UsageSourceProviderEvent = "provider_event"
	UsageSourceCLIEvent      = "cli_event"
	UsageSourceEstimate      = "estimate"
	UsageSourceNone          = "none"
)

// ModelPrice defines versioned per-1M token pricing in USD micros (1 USD = 1,000,000 micros).
type ModelPrice struct {
	ID                     int64     `json:"id"`
	Engine                 string    `json:"engine"`
	Model                  string    `json:"model"`
	InputMicrosPer1M       int64     `json:"input_micros_per_1m"`
	OutputMicrosPer1M      int64     `json:"output_micros_per_1m"`
	CachedInputMicrosPer1M int64     `json:"cached_input_micros_per_1m"`
	ReasoningMicrosPer1M   int64     `json:"reasoning_micros_per_1m"`
	EffectiveFrom          time.Time `json:"effective_from"`
	CreatedAt              time.Time `json:"created_at"`
}

// TokenCounts holds reported token metrics for cost computation.
type TokenCounts struct {
	InputTokens       int64
	OutputTokens      int64
	CachedInputTokens int64
	ReasoningTokens   int64
	// BreakdownIncluded marks cached and reasoning tokens as subsets of InputTokens and OutputTokens
	// (OpenAI-style usage). Each token is then billed once: cached input at the cached rate, and
	// reasoning at the reasoning rate only when the price sets one, otherwise at the output rate.
	BreakdownIncluded bool
}

// CostResult describes computed or reported cost and its provenance.
type CostResult struct {
	CostMicros  *int64
	CostUSD     *float64
	CostBasis   string
	UsageSource string
	ReportedAt  *time.Time
}

// ComputeCost resolves request cost from provider-reported USD, CLI subscription semantics, or model_prices.
func ComputeCost(
	ctx context.Context,
	db *pgxpool.Pool,
	engine, model string,
	at time.Time,
	tokens TokenCounts,
	reportedUSD *float64,
	authMethod string,
	isCLI bool,
) CostResult {
	now := at.UTC()
	if now.IsZero() {
		now = time.Now().UTC()
	}
	hasTokens := tokens.InputTokens > 0 || tokens.OutputTokens > 0 || tokens.CachedInputTokens > 0 || tokens.ReasoningTokens > 0
	src := UsageSourceNone
	if hasTokens {
		if isCLI {
			src = UsageSourceCLIEvent
		} else {
			src = UsageSourceProviderEvent
		}
	}

	if reportedUSD != nil {
		micros := int64(math.Round(*reportedUSD * 1_000_000))
		usd := *reportedUSD
		ts := now
		return CostResult{
			CostMicros:  &micros,
			CostUSD:     &usd,
			CostBasis:   CostBasisProviderReported,
			UsageSource: UsageSourceProviderEvent,
			ReportedAt:  &ts,
		}
	}

	if isCLI && strings.EqualFold(strings.TrimSpace(authMethod), "subscription") {
		var rep *time.Time
		if hasTokens {
			ts := now
			rep = &ts
		}
		return CostResult{
			CostMicros:  nil,
			CostUSD:     nil,
			CostBasis:   CostBasisSubscription,
			UsageSource: src,
			ReportedAt:  rep,
		}
	}

	if hasTokens && db != nil && strings.TrimSpace(engine) != "" {
		price, ok := lookupEffectivePrice(ctx, db, engine, model, now)
		if ok {
			total := priceTokens(tokens, price)
			micros := (total + 500_000) / 1_000_000
			usd := float64(micros) / 1_000_000.0
			ts := now
			return CostResult{
				CostMicros:  &micros,
				CostUSD:     &usd,
				CostBasis:   CostBasisComputed,
				UsageSource: src,
				ReportedAt:  &ts,
			}
		}
	}

	var rep *time.Time
	if hasTokens {
		ts := now
		rep = &ts
	}
	return CostResult{
		CostMicros:  nil,
		CostUSD:     nil,
		CostBasis:   CostBasisUnknown,
		UsageSource: src,
		ReportedAt:  rep,
	}
}

func lookupEffectivePrice(ctx context.Context, db *pgxpool.Pool, engine, model string, at time.Time) (ModelPrice, bool) {
	var p ModelPrice
	err := db.QueryRow(ctx, `
		SELECT id, engine, model, input_micros_per_1m, output_micros_per_1m, cached_input_micros_per_1m, reasoning_micros_per_1m, effective_from, created_at
		FROM model_prices
		WHERE engine = $1 AND model IN ($2, '*') AND effective_from <= $3
		ORDER BY (CASE WHEN model = $2 THEN 0 ELSE 1 END), effective_from DESC, id DESC
		LIMIT 1`, engine, model, at).
		Scan(&p.ID, &p.Engine, &p.Model, &p.InputMicrosPer1M, &p.OutputMicrosPer1M, &p.CachedInputMicrosPer1M, &p.ReasoningMicrosPer1M, &p.EffectiveFrom, &p.CreatedAt)
	if err != nil {
		return ModelPrice{}, false
	}
	return p, true
}

// ListPrices lists configured model prices ordered by engine, model, effective_from DESC.
func ListPrices(ctx context.Context, db *pgxpool.Pool) ([]ModelPrice, error) {
	rows, err := db.Query(ctx, `
		SELECT id, engine, model, input_micros_per_1m, output_micros_per_1m, cached_input_micros_per_1m, reasoning_micros_per_1m, effective_from, created_at
		FROM model_prices ORDER BY engine, model, effective_from DESC, id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ModelPrice{}
	for rows.Next() {
		var p ModelPrice
		if err := rows.Scan(&p.ID, &p.Engine, &p.Model, &p.InputMicrosPer1M, &p.OutputMicrosPer1M, &p.CachedInputMicrosPer1M, &p.ReasoningMicrosPer1M, &p.EffectiveFrom, &p.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// CreatePrice creates a versioned model price entry.
func CreatePrice(ctx context.Context, s *store.Store, p ModelPrice) (ModelPrice, error) {
	if p.EffectiveFrom.IsZero() {
		p.EffectiveFrom = time.Now().UTC()
	}
	var out ModelPrice
	err := s.Conn(ctx).QueryRow(ctx, `
		INSERT INTO model_prices (engine, model, input_micros_per_1m, output_micros_per_1m, cached_input_micros_per_1m, reasoning_micros_per_1m, effective_from)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		RETURNING id, engine, model, input_micros_per_1m, output_micros_per_1m, cached_input_micros_per_1m, reasoning_micros_per_1m, effective_from, created_at`,
		strings.TrimSpace(p.Engine), strings.TrimSpace(p.Model),
		p.InputMicrosPer1M, p.OutputMicrosPer1M, p.CachedInputMicrosPer1M, p.ReasoningMicrosPer1M, p.EffectiveFrom.UTC(),
	).Scan(&out.ID, &out.Engine, &out.Model, &out.InputMicrosPer1M, &out.OutputMicrosPer1M, &out.CachedInputMicrosPer1M, &out.ReasoningMicrosPer1M, &out.EffectiveFrom, &out.CreatedAt)
	return out, err
}

// UpdatePrice updates an existing model price entry.
func UpdatePrice(ctx context.Context, s *store.Store, id int64, p ModelPrice) (ModelPrice, error) {
	if p.EffectiveFrom.IsZero() {
		p.EffectiveFrom = time.Now().UTC()
	}
	var out ModelPrice
	err := s.Conn(ctx).QueryRow(ctx, `
		UPDATE model_prices
		SET engine=$2, model=$3, input_micros_per_1m=$4, output_micros_per_1m=$5, cached_input_micros_per_1m=$6, reasoning_micros_per_1m=$7, effective_from=$8
		WHERE id=$1
		RETURNING id, engine, model, input_micros_per_1m, output_micros_per_1m, cached_input_micros_per_1m, reasoning_micros_per_1m, effective_from, created_at`,
		id, strings.TrimSpace(p.Engine), strings.TrimSpace(p.Model),
		p.InputMicrosPer1M, p.OutputMicrosPer1M, p.CachedInputMicrosPer1M, p.ReasoningMicrosPer1M, p.EffectiveFrom.UTC(),
	).Scan(&out.ID, &out.Engine, &out.Model, &out.InputMicrosPer1M, &out.OutputMicrosPer1M, &out.CachedInputMicrosPer1M, &out.ReasoningMicrosPer1M, &out.EffectiveFrom, &out.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return ModelPrice{}, store.ErrNotFound
	}
	return out, err
}

// DeletePrice deletes a model price entry by ID.
func DeletePrice(ctx context.Context, s *store.Store, id int64) (bool, error) {
	tag, err := s.Conn(ctx).Exec(ctx, `DELETE FROM model_prices WHERE id=$1`, id)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() > 0, nil
}

// UsageGroupRow represents aggregated usage & cost grouped by app, profile, engine, or account.
type UsageGroupRow struct {
	Key               string   `json:"key"`
	Label             string   `json:"label"`
	Requests          int64    `json:"requests"`
	Failures          int64    `json:"failures"`
	InputTokens       int64    `json:"input_tokens"`
	OutputTokens      int64    `json:"output_tokens"`
	CachedInputTokens int64    `json:"cached_input_tokens"`
	ReasoningTokens   int64    `json:"reasoning_tokens"`
	CostMicros        *int64   `json:"cost_micros"`
	CostUSD           *float64 `json:"cost_usd"`
	DurationMS        int64    `json:"duration_ms"`
}

// GroupedSummary returns usage aggregated by groupBy ("app", "profile", "engine", "account") and optional cost_basis filter.
func GroupedSummary(ctx context.Context, db *pgxpool.Pool, f store.UsageFilter, groupBy, costBasis string) ([]UsageGroupRow, error) {
	where := []string{"TRUE"}
	args := []any{}
	add := func(cond string, val any) {
		args = append(args, val)
		where = append(where, cond+"$"+strconv.Itoa(len(args)))
	}
	if f.Application != "" {
		add("r.application_id = ", f.Application)
	}
	if f.Account != "" {
		add("r.account_id = ", f.Account)
	}
	if f.Engine != "" {
		add("r.engine = ", f.Engine)
	}
	if f.Profile != "" {
		add("r.profile = ", f.Profile)
	}
	if f.From != "" {
		args = append(args, f.From)
		where = append(where, "r.started_at >= $"+strconv.Itoa(len(args))+"::timestamptz")
	}
	if f.To != "" {
		args = append(args, f.To)
		where = append(where, "r.started_at < $"+strconv.Itoa(len(args))+"::timestamptz")
	}
	if costBasis != "" {
		add("r.cost_basis = ", costBasis)
	}

	var keyExpr, labelExpr, joinClause string
	switch groupBy {
	case "app":
		keyExpr = "COALESCE(r.application_id, '')"
		labelExpr = "COALESCE(a.name, r.application_id, 'Unknown')"
		joinClause = "LEFT JOIN applications a ON a.id = r.application_id"
	case "profile":
		keyExpr = "r.profile"
		labelExpr = "r.profile"
	case "engine":
		keyExpr = "COALESCE(r.engine, 'unknown')"
		labelExpr = "COALESCE(r.engine, 'unknown')"
	case "account":
		keyExpr = "COALESCE(r.account_id, '')"
		labelExpr = "COALESCE(c.name, r.account_id, 'Unassigned')"
		joinClause = "LEFT JOIN accounts c ON c.id = r.account_id"
	default:
		return nil, errors.New("invalid group_by")
	}

	q := `SELECT ` + keyExpr + ` AS k, ` + labelExpr + ` AS lbl,
		COUNT(*),
		COUNT(*) FILTER (WHERE r.status <> 'succeeded'),
		COALESCE(SUM(r.input_tokens), 0),
		COALESCE(SUM(r.output_tokens), 0),
		COALESCE(SUM(COALESCE(r.cached_input_tokens, r.cached_read_tokens, 0)), 0),
		COALESCE(SUM(COALESCE(r.reasoning_tokens, 0)), 0),
		CASE WHEN COUNT(r.cost_micros) > 0 THEN SUM(r.cost_micros) ELSE NULL END,
		COALESCE(SUM(r.duration_ms), 0)
	FROM requests r ` + joinClause + `
	WHERE ` + strings.Join(where, " AND ") + `
	GROUP BY 1, 2
	ORDER BY COUNT(*) DESC, 1 ASC`

	rows, err := db.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []UsageGroupRow{}
	for rows.Next() {
		var row UsageGroupRow
		var micros *int64
		if err := rows.Scan(&row.Key, &row.Label, &row.Requests, &row.Failures, &row.InputTokens, &row.OutputTokens, &row.CachedInputTokens, &row.ReasoningTokens, &micros, &row.DurationMS); err != nil {
			return nil, err
		}
		row.CostMicros = micros
		if micros != nil {
			usd := float64(*micros) / 1_000_000.0
			row.CostUSD = &usd
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

// priceTokens returns the cost in micro-USD times one million for the tokens at the given price.
func priceTokens(tokens TokenCounts, price ModelPrice) int64 {
	in, out, reasoning := tokens.InputTokens, tokens.OutputTokens, tokens.ReasoningTokens
	if tokens.BreakdownIncluded {
		in = max(in-tokens.CachedInputTokens, 0)
		if price.ReasoningMicrosPer1M > 0 {
			out = max(out-reasoning, 0)
		} else {
			reasoning = 0
		}
	}
	return in*price.InputMicrosPer1M + out*price.OutputMicrosPer1M +
		tokens.CachedInputTokens*price.CachedInputMicrosPer1M + reasoning*price.ReasoningMicrosPer1M
}
