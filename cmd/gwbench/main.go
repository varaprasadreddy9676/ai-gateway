// Command gwbench runs the reproducible benchmark suite against a running gateway and writes a JSON report.
//
//	gwbench --base http://127.0.0.1:8080 --key-a gwk_... --key-b gwk_... --chat-profile P --embed-profile E --out report.json
//
// Exit status: 0 ok, 2 if --enforce is set and a threshold regressed, 1 on usage or I/O errors.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/signal"

	"github.com/varaprasadreddy9676/ai-gateway/internal/bench"
	"github.com/varaprasadreddy9676/ai-gateway/internal/buildinfo"
)

func main() {
	cfg := bench.DefaultConfig()
	var out, thresholds string
	var enforce bool
	flag.StringVar(&cfg.Base, "base", "http://127.0.0.1:8080", "gateway base URL")
	flag.StringVar(&cfg.KeyA, "key-a", os.Getenv("GW_BENCH_KEY_A"), "application key for tenant A (or GW_BENCH_KEY_A)")
	flag.StringVar(&cfg.KeyB, "key-b", os.Getenv("GW_BENCH_KEY_B"), "second tenant's key for mixed-tenant and noisy-neighbor runs (or GW_BENCH_KEY_B)")
	flag.StringVar(&cfg.ChatProfile, "chat-profile", "", "model profile for chat workloads")
	flag.StringVar(&cfg.EmbedProfile, "embed-profile", "", "embedding profile")
	flag.StringVar(&cfg.Rate429Profile, "rate429-profile", "", "profile whose provider answers 429")
	flag.StringVar(&cfg.AgentProfile, "agent-profile", "", "agent profile for CLI task workloads")
	flag.StringVar(&cfg.TranscribeProfile, "transcribe-profile", "", "transcription profile")
	flag.IntVar(&cfg.Requests, "requests", cfg.Requests, "requests per workload")
	flag.IntVar(&cfg.Concurrency, "concurrency", cfg.Concurrency, "concurrent requests")
	flag.IntVar(&cfg.NoisyHammer, "noisy-concurrency", cfg.NoisyHammer, "noisy neighbor's concurrency")
	flag.StringVar(&cfg.ProviderMode, "provider-mode", cfg.ProviderMode, "synthetic (mock provider) or live; recorded in the report")
	flag.StringVar(&out, "out", "bench-report.json", "report path ('-' for stdout)")
	flag.StringVar(&thresholds, "thresholds", "", "thresholds JSON (see bench/thresholds.json)")
	flag.BoolVar(&enforce, "enforce", false, "exit 2 when a threshold regressed")
	flag.Parse()
	if cfg.KeyA == "" {
		fmt.Fprintln(os.Stderr, "--key-a is required")
		os.Exit(1)
	}
	if thresholds != "" {
		b, err := os.ReadFile(thresholds)
		if err == nil {
			err = json.Unmarshal(b, &cfg.Thresholds)
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, "thresholds:", err)
			os.Exit(1)
		}
	}
	cfg.Build = map[string]any{"version": buildinfo.Version, "commit": buildinfo.Commit, "date": buildinfo.Date}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	rep := bench.RunSuite(ctx, cfg)
	b := rep.JSON()
	if out == "-" {
		os.Stdout.Write(b)
	} else if err := os.WriteFile(out, b, 0o644); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	skipped := 0
	for _, r := range rep.Results {
		if r.Status == "skipped" {
			skipped++
		}
	}
	fmt.Fprintf(os.Stderr, "%d workloads, %d skipped, %d regressions\n", len(rep.Results), skipped, len(rep.Regressions))
	for _, r := range rep.Regressions {
		fmt.Fprintln(os.Stderr, "REGRESSION:", r)
	}
	if enforce && len(rep.Regressions) > 0 {
		os.Exit(2)
	}
}
