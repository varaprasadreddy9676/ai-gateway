// Package analysis supports the opt-in, pinned analysis runtime: discovery of what it contains and the
// reproducibility manifest written next to a run's outputs. The gateway does not know what the analysis
// means; it records enough for someone to rerun it and compare checksums.
package analysis

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

var pinned = regexp.MustCompile(`^[^\s@]+@sha256:[0-9a-f]{64}$`)

type Runtime struct {
	Available     bool           `json:"available"`
	Image         string         `json:"image,omitempty"`
	ImageDigest   string         `json:"image_digest,omitempty"`
	Architecture  string         `json:"architecture,omitempty"`
	Tools         map[string]any `json:"tools,omitempty"`
	Reason        string         `json:"reason,omitempty"`
	Controls      map[string]any `json:"controls"`
	PackagesFresh bool           `json:"-"`
}

// Discover reports the configured runtime. GW_ANALYSIS_IMAGE must be pinned by digest
// (repo@sha256:...); a mutable tag is refused, since it would make runs unrepeatable.
// GW_ANALYSIS_PACKAGES_FILE is the JSON produced by docker/analysis/build.sh.
func Discover(getenv func(string) string) Runtime {
	rt := Runtime{Controls: map[string]any{
		"data_mounts":          "read-only (/mounts/<alias>, /inputs)",
		"scratch":              "/scratch, memory-backed, 256 MiB, not retained",
		"artifacts":            "/out, bounded by the artifact count and byte limits",
		"code_execution":       "requires input.analysis.allow_code_execution=true on each task",
		"network":              "the task network of the engine's account (isolated unless the engine needs its vendor API); set per deployment",
		"cpu_memory_time":      "profile limits (timeout_s) and runner memory/CPU limits",
		"secrets":              "engine credentials are injected for the CLI itself; generated programs run in the same container, so do not mount secrets as data",
		"output_bound":         "artifact count and byte limits apply",
		"reproducibility_file": "/out/reproducibility.json",
	}}
	img := strings.TrimSpace(getenv("GW_ANALYSIS_IMAGE"))
	switch {
	case img == "":
		rt.Reason = "not configured (GW_ANALYSIS_IMAGE is empty); the analysis runtime is opt-in"
		return rt
	case !pinned.MatchString(img):
		rt.Reason = "GW_ANALYSIS_IMAGE must be pinned by digest (name@sha256:...)"
		return rt
	}
	rt.Available, rt.Image = true, img
	rt.ImageDigest = img[strings.Index(img, "@")+1:]
	if f := strings.TrimSpace(getenv("GW_ANALYSIS_PACKAGES_FILE")); f != "" {
		if b, err := os.ReadFile(f); err == nil {
			var p struct {
				Architecture string         `json:"architecture"`
				Tools        map[string]any `json:"tools"`
			}
			if json.Unmarshal(b, &p) == nil {
				rt.Architecture, rt.Tools = p.Architecture, p.Tools
			}
		}
	}
	if rt.Tools == nil {
		rt.Reason = "package versions unknown: set GW_ANALYSIS_PACKAGES_FILE to the output of docker/analysis/build.sh"
	}
	return rt
}

type FileEntry struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
	Role   string `json:"role"` // script | output
}

type Manifest struct {
	Version     int            `json:"manifest_version"`
	Image       string         `json:"image"`
	ImageDigest string         `json:"image_digest"`
	Seed        *int64         `json:"seed,omitempty"`
	Inputs      []any          `json:"inputs"`
	Scripts     []FileEntry    `json:"scripts"`
	Outputs     []FileEntry    `json:"outputs"`
	Notes       map[string]any `json:"notes"`
}

func scriptExt(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".py", ".sql", ".r", ".sh", ".ipynb":
		return true
	}
	return false
}

// WriteManifest walks outDir and writes reproducibility.json there. Scripts are files with a script
// extension; they and every other output are checksummed. Inputs are the pinned mounts' manifest digests.
func WriteManifest(outDir, image string, seed *int64, inputs []any) error {
	m := Manifest{Version: 1, Image: image, ImageDigest: image[strings.Index(image, "@")+1:], Seed: seed, Inputs: inputs, Scripts: []FileEntry{}, Outputs: []FileEntry{},
		Notes: map[string]any{"seed": "recorded as given; the gateway cannot verify the program used it", "scope": "scripts must be saved under /out to be recorded"}}
	if m.Inputs == nil {
		m.Inputs = []any{}
	}
	err := filepath.WalkDir(outDir, func(p string, d fs.DirEntry, werr error) error {
		if werr != nil || d.IsDir() || !d.Type().IsRegular() {
			return werr
		}
		rel, _ := filepath.Rel(outDir, p)
		rel = filepath.ToSlash(rel)
		if rel == "reproducibility.json" {
			return nil
		}
		f, err := os.Open(p)
		if err != nil {
			return err
		}
		defer f.Close()
		h := sha256.New()
		n, err := io.Copy(h, f)
		if err != nil {
			return err
		}
		e := FileEntry{Path: rel, SHA256: hex.EncodeToString(h.Sum(nil)), Size: n, Role: "output"}
		if scriptExt(rel) {
			e.Role = "script"
			m.Scripts = append(m.Scripts, e)
		} else {
			m.Outputs = append(m.Outputs, e)
		}
		return nil
	})
	if err != nil {
		return err
	}
	sort.Slice(m.Scripts, func(i, j int) bool { return m.Scripts[i].Path < m.Scripts[j].Path })
	sort.Slice(m.Outputs, func(i, j int) bool { return m.Outputs[i].Path < m.Outputs[j].Path })
	b, _ := json.MarshalIndent(m, "", "  ")
	return os.WriteFile(filepath.Join(outDir, "reproducibility.json"), b, 0o644)
}
