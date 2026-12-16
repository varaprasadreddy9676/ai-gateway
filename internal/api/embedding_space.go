package api

import (
	"context"
	"errors"
	"fmt"
	"github.com/varaprasadreddy9676/ai-gateway/internal/modelgw"
	"github.com/varaprasadreddy9676/ai-gateway/internal/router"
	"net/http"
	"os"
	"strconv"
)

// embeddingLimits bounds one request. Both are configurable; defaults are conservative.
type embeddingLimits struct{ maxItems, maxItemBytes, maxTotalBytes int }

func loadEmbeddingLimits() embeddingLimits {
	return embeddingLimits{
		maxItems:      int(envInt64Value("GW_EMBEDDING_MAX_ITEMS", 256)),
		maxItemBytes:  int(envInt64Value("GW_EMBEDDING_MAX_ITEM_BYTES", 64<<10)),
		maxTotalBytes: int(envInt64Value("GW_EMBEDDING_MAX_TOTAL_BYTES", 1<<20)),
	}
}

func envInt64Value(key string, def int64) int64 {
	if n, err := strconv.ParseInt(os.Getenv(key), 10, 64); err == nil && n > 0 {
		return n
	}
	return def
}

// validate reports the first problem with input as (index, reason). index is -1 for batch-level limits.
func (l embeddingLimits) validate(input []string) (int, string) {
	if len(input) > l.maxItems {
		return -1, fmt.Sprintf("a batch holds at most %d inputs", l.maxItems)
	}
	total := 0
	for i, s := range input {
		if s == "" {
			return i, "input must not be empty"
		}
		if len(s) > l.maxItemBytes {
			return i, fmt.Sprintf("input exceeds %d bytes", l.maxItemBytes)
		}
		total += len(s)
	}
	if total > l.maxTotalBytes {
		return -1, fmt.Sprintf("a batch holds at most %d bytes of text", l.maxTotalBytes)
	}
	return -1, ""
}

// embeddingPin is what a profile requires of whichever target serves embeddings.
type embeddingPin struct {
	Space      string
	Dimensions int
}

func (s *Server) embeddingPin(ctx context.Context, app, profile string) (embeddingPin, error) {
	var pin embeddingPin
	err := s.Store.DB.QueryRow(ctx, `SELECT embedding_space, embedding_dimensions FROM profiles WHERE name=$1`, profile).Scan(&pin.Space, &pin.Dimensions)
	return pin, err
}

// targetSpace returns the vector space declared for the target (profile, engine, model) that routing chose.
func (s *Server) targetSpace(ctx context.Context, profile, engine, model string) string {
	var space string
	_ = s.Store.DB.QueryRow(ctx, `SELECT t.embedding_space FROM profile_targets t JOIN profiles p ON p.id=t.profile_id WHERE p.name=$1 AND t.engine=$2 AND t.model=$3 ORDER BY t.position LIMIT 1`, profile, engine, model).Scan(&space)
	return space
}

func firstDim(out modelgw.Embeddings) int {
	if len(out.Data) == 0 {
		return 0
	}
	return len(out.Data[0].Vector)
}

// checkEmbeddingResult refuses a result that does not match the request before any vector is returned.
func checkEmbeddingResult(out modelgw.Embeddings, want int, pin embeddingPin) string {
	if len(out.Data) != want {
		return fmt.Sprintf("the provider returned %d vectors for %d inputs", len(out.Data), want)
	}
	seen := make(map[int]bool, want)
	dim := len(out.Data[0].Vector)
	for _, d := range out.Data {
		if d.Index < 0 || d.Index >= want || seen[d.Index] {
			return "the provider returned an invalid or duplicate input index"
		}
		seen[d.Index] = true
		if len(d.Vector) == 0 || len(d.Vector) != dim {
			return "the provider returned vectors of inconsistent dimension"
		}
	}
	if pin.Dimensions > 0 && dim != pin.Dimensions {
		return fmt.Sprintf("the provider returned %d-dimensional vectors but the profile is pinned to %d", dim, pin.Dimensions)
	}
	return ""
}

// selectEmbeddingTarget picks the next eligible target, skipping any whose declared space differs
// from the profile's pin. Skipped targets are never called, so no vector from another space is
// produced.
func (s *Server) selectEmbeddingTarget(r *http.Request, profile string, pin embeddingPin, tried map[string]bool) (router.Candidate, error) {
	skipped := map[string]bool{}
	for k := range tried {
		skipped[k] = true
	}
	for {
		c, _, err := router.Select(r.Context(), s.Store.DB, appID(r), profile, skipped)
		if err != nil {
			if len(skipped) > len(tried) {
				return router.Candidate{}, errEmbeddingSpaceMismatch
			}
			return router.Candidate{}, err
		}
		if pin.Space == "" || s.targetSpace(r.Context(), profile, c.Engine, c.Model) == pin.Space {
			return c, nil
		}
		skipped[c.AccountID] = true
	}
}

var errEmbeddingSpaceMismatch = errors.New("embedding_space_mismatch")

func (s *Server) embeddingSelectFailure(w http.ResponseWriter, r *http.Request, err error, pin embeddingPin) {
	if errors.Is(err, errEmbeddingSpaceMismatch) {
		fail(w, r, 409, "embedding_space_mismatch", "no eligible target produces the embedding space this profile is pinned to; mixing vector spaces would corrupt the index", map[string]string{"embedding_space": pin.Space})
		return
	}
	s.taskFailure(w, r, err)
}
