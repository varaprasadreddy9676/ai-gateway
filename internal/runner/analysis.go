package runner

// AnalysisInfo marks a run on the pinned analysis runtime; the runner writes /out/reproducibility.json.
type AnalysisInfo struct {
	Image  string
	Seed   *int64
	Inputs []any
}

func imageFor(def string, req Request) string {
	if req.Image != "" {
		return req.Image
	}
	return def
}
