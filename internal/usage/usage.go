package usage

import (
	"context"

	"github.com/varaprasadreddy9676/ai-gateway/internal/store"
)

func Summary(ctx context.Context, s *store.Store, f store.UsageFilter) (store.UsageSummary, error) {
	return s.UsageSummary(ctx, f)
}
func Requests(ctx context.Context, s *store.Store, f store.UsageFilter, limit, offset int) ([]store.RequestRow, error) {
	return s.ListRequests(ctx, f, limit, offset)
}
