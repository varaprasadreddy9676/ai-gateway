package docadapt

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// ---- parameters ----

// NormalizeParams validates the caller's parameters for an adapter and returns the canonical form that
// is stored in the artifact and hashed into the reuse key. Unknown or mistyped parameters are an error:
// silently ignoring one would let two different requests share an artifact.
func NormalizeParams(adapter string, raw map[string]any) (map[string]any, error) {
	spec := map[string]string{}
	switch adapter {
	case "pdf-text":
		spec = map[string]string{"first_page": "int", "last_page": "int"}
	case "xlsx":
		spec = map[string]string{"sheets": "strings"}
	case "csv":
		spec = map[string]string{"delimiter": "char"}
	case "docx":
		spec = map[string]string{"include_tables": "bool", "include_headers_footers": "bool"}
	case "log":
		spec = map[string]string{"max_lines": "int"}
	case "ocr", "audio-transcript":
		spec = map[string]string{"language": "string"}
	}
	out := map[string]any{}
	for k, v := range raw {
		kind, ok := spec[k]
		if !ok {
			return nil, fmt.Errorf("parameter %q is not accepted by adapter %q", k, adapter)
		}
		switch kind {
		case "int":
			f, ok := v.(float64)
			if !ok || f != float64(int(f)) || f < 1 {
				return nil, fmt.Errorf("parameter %q must be a positive integer", k)
			}
			out[k] = int(f)
		case "bool":
			b, ok := v.(bool)
			if !ok {
				return nil, fmt.Errorf("parameter %q must be a boolean", k)
			}
			out[k] = b
		case "string":
			s, ok := v.(string)
			if !ok || s == "" || len(s) > 32 {
				return nil, fmt.Errorf("parameter %q must be a short string", k)
			}
			out[k] = s
		case "char":
			s, ok := v.(string)
			if !ok || utf8.RuneCountInString(s) != 1 || s == "\"" || s == "\n" || s == "\r" {
				return nil, fmt.Errorf("parameter %q must be a single character other than a quote or newline", k)
			}
			out[k] = s
		case "strings":
			l, ok := v.([]any)
			if !ok || len(l) == 0 || len(l) > 100 {
				return nil, fmt.Errorf("parameter %q must be a non-empty list of strings", k)
			}
			ss := make([]string, len(l))
			for i, e := range l {
				s, ok := e.(string)
				if !ok || s == "" {
					return nil, fmt.Errorf("parameter %q must be a non-empty list of strings", k)
				}
				ss[i] = s
			}
			sort.Strings(ss)
			out[k] = ss
		}
	}
	if f, l := intParam(out, "first_page"), intParam(out, "last_page"); f > 0 && l > 0 && f > l {
		return nil, errors.New("first_page must not exceed last_page")
	}
	return out, nil
}

func intParam(p map[string]any, k string) int { v, _ := p[k].(int); return v }

// ParamsDigestInput is the canonical JSON that is hashed for the reuse key (maps marshal key-sorted).
func ParamsDigestInput(p map[string]any) []byte {
	if p == nil {
		p = map[string]any{}
	}
	b, _ := json.Marshal(p)
	return b
}

// ---- docx ----

type docxNode struct {
	XMLName xml.Name
	Attrs   []xml.Attr `xml:",any,attr"`
	Content string     `xml:",chardata"`
	Nodes   []docxNode `xml:",any"`
}

func docxText(n *docxNode) string {
	var sb strings.Builder
	var walk func(*docxNode)
	walk = func(n *docxNode) {
		switch n.XMLName.Local {
		case "t":
			sb.WriteString(n.Content)
		case "tab":
			sb.WriteByte('\t')
		case "br", "cr":
			sb.WriteByte('\n')
		}
		for i := range n.Nodes {
			walk(&n.Nodes[i])
		}
	}
	walk(n)
	return sb.String()
}

func extractDOCX(ctx context.Context, data []byte, lim Limits, params map[string]any, a *Artifact) error {
	if bytes.HasPrefix(data, []byte{0xD0, 0xCF, 0x11, 0xE0}) {
		// An encrypted OOXML package is an OLE container, not a zip: report it instead of guessing.
		a.Units = append(a.Units, Unit{Part: "document", Status: "failed", Reason: "password_protected_or_legacy_format"})
		return nil
	}
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return fmt.Errorf("docx could not be parsed")
	}
	var doc *zip.File
	media := 0
	for _, f := range zr.File {
		if f.Name == "word/document.xml" {
			doc = f
		}
		if strings.HasPrefix(f.Name, "word/media/") {
			media++
		}
	}
	if doc == nil {
		return fmt.Errorf("docx body missing")
	}
	b, err := readZipFile(doc)
	if err != nil {
		return err
	}
	var root docxNode
	if xml.Unmarshal(b, &root) != nil {
		return fmt.Errorf("docx body unreadable")
	}
	includeTables := true
	if v, ok := params["include_tables"].(bool); ok {
		includeTables = v
	}
	var body *docxNode
	for i := range root.Nodes {
		if root.Nodes[i].XMLName.Local == "body" {
			body = &root.Nodes[i]
		}
	}
	if body == nil {
		return fmt.Errorf("docx body unreadable")
	}
	var buf lineBuf
	tableN := 0
	bodyLines := 0
	var tables []Unit
	for i := range body.Nodes {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		n := &body.Nodes[i]
		switch n.XMLName.Local {
		case "p":
			if t := strings.TrimSpace(docxText(n)); t != "" {
				for _, l := range strings.Split(t, "\n") {
					buf.add(l)
				}
				bodyLines++
			}
		case "tbl":
			tableN++
			if !includeTables {
				continue
			}
			start := len(buf.lines) + 1
			for ri := range n.Nodes {
				if n.Nodes[ri].XMLName.Local != "tr" {
					continue
				}
				var cells []string
				for ci := range n.Nodes[ri].Nodes {
					if n.Nodes[ri].Nodes[ci].XMLName.Local == "tc" {
						cells = append(cells, strings.ReplaceAll(strings.TrimSpace(docxText(&n.Nodes[ri].Nodes[ci])), "\n", " "))
					}
				}
				buf.add(strings.Join(cells, " | "))
			}
			part := "table:" + strconv.Itoa(tableN)
			u := Unit{Part: part, Status: "ok"}
			if len(buf.lines) >= start {
				a.Map = append(a.Map, Segment{Part: part, StartLine: start, EndLine: len(buf.lines)})
			} else {
				u.Status, u.Reason = "empty", "no_rows"
			}
			tables = append(tables, u)
		}
		if len(buf.lines) > lim.MaxCells {
			return ErrTooLarge
		}
	}
	// Headers and footers come after the body so the body's line numbers never move.
	var hfUnits []Unit
	includeHF := true
	if v, ok := params["include_headers_footers"].(bool); ok {
		includeHF = v
	}
	if includeHF {
		var names []string
		for _, f := range zr.File {
			if (strings.HasPrefix(f.Name, "word/header") || strings.HasPrefix(f.Name, "word/footer")) && strings.HasSuffix(f.Name, ".xml") {
				names = append(names, f.Name)
			}
		}
		// headers first, then footers, each in name order
		sort.Slice(names, func(i, j int) bool {
			hi, hj := strings.HasPrefix(names[i], "word/header"), strings.HasPrefix(names[j], "word/header")
			if hi != hj {
				return hi
			}
			return names[i] < names[j]
		})
		for _, name := range names {
			var zf *zip.File
			for _, f := range zr.File {
				if f.Name == name {
					zf = f
				}
			}
			kind := "header"
			if strings.HasPrefix(name, "word/footer") {
				kind = "footer"
			}
			part := kind + ":" + strings.TrimSuffix(strings.TrimPrefix(name, "word/"+kind), ".xml")
			if strings.HasSuffix(part, ":") {
				part += "1"
			}
			hb, err := readZipFile(zf)
			var hroot docxNode
			if err != nil || xml.Unmarshal(hb, &hroot) != nil {
				hfUnits = append(hfUnits, Unit{Part: part, Status: "failed", Reason: "part_unreadable"})
				continue
			}
			start := len(buf.lines) + 1
			for i := range hroot.Nodes {
				if hroot.Nodes[i].XMLName.Local == "p" {
					if t := strings.TrimSpace(docxText(&hroot.Nodes[i])); t != "" {
						for _, l := range strings.Split(t, "\n") {
							buf.add(l)
						}
					}
				}
			}
			if len(buf.lines) >= start {
				a.Map = append(a.Map, Segment{Part: part, StartLine: start, EndLine: len(buf.lines)})
				hfUnits = append(hfUnits, Unit{Part: part, Status: "ok"})
			} else {
				hfUnits = append(hfUnits, Unit{Part: part, Status: "empty", Reason: "no_text"})
			}
		}
	}
	// the body map is every line outside a table
	covered := make([]bool, len(buf.lines)+2)
	for _, s := range a.Map {
		for l := s.StartLine; l <= s.EndLine; l++ {
			covered[l] = true
		}
	}
	tableSegs := a.Map
	a.Map = nil
	startAt := 0
	for l := 1; l <= len(buf.lines)+1; l++ {
		if l <= len(buf.lines) && !covered[l] {
			if startAt == 0 {
				startAt = l
			}
			continue
		}
		if startAt != 0 {
			a.Map = append(a.Map, Segment{Part: "body", StartLine: startAt, EndLine: l - 1})
			startAt = 0
		}
	}
	a.Map = append(a.Map, tableSegs...)
	sort.Slice(a.Map, func(i, j int) bool { return a.Map[i].StartLine < a.Map[j].StartLine })
	bu := Unit{Part: "body", Status: "ok"}
	switch {
	case bodyLines == 0 && media > 0:
		bu.Status, bu.Reason = "empty", "images_only_requires_ocr"
	case bodyLines == 0:
		bu.Status, bu.Reason = "empty", "no_text"
	}
	a.Units = append(a.Units, bu)
	a.Units = append(a.Units, tables...)
	a.Units = append(a.Units, hfUnits...)
	if media > 0 && bodyLines > 0 {
		a.Units = append(a.Units, Unit{Part: "images", Status: "empty", Reason: "embedded_images_not_read"})
	}
	a.Text = strings.Join(buf.lines, "\n")
	return nil
}

// ---- log ----

func extractLog(ctx context.Context, data []byte, params map[string]any, a *Artifact) error {
	if bytes.IndexByte(data, 0) >= 0 {
		a.Units = append(a.Units, Unit{Part: "file", Status: "failed", Reason: "binary_content"})
		return nil
	}
	max := intParam(params, "max_lines")
	text := string(data)
	lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	if text == "" {
		a.Units = append(a.Units, Unit{Part: "file", Status: "empty", Reason: "no_lines"})
		return nil
	}
	const chunk = 1000
	var out []string
	truncated := false
	for i := 0; i < len(lines); i += chunk {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		end := i + chunk
		if end > len(lines) {
			end = len(lines)
		}
		part := fmt.Sprintf("lines:%d-%d", i+1, end)
		u := Unit{Part: part, Status: "ok"}
		start := len(out) + 1
		for n := i; n < end; n++ {
			if max > 0 && n >= max {
				truncated = true
				break
			}
			l := strings.TrimSuffix(lines[n], "\r")
			if !utf8.ValidString(l) {
				l = strings.ToValidUTF8(l, "\uFFFD")
				u.Status, u.Reason = "failed", "invalid_utf8_replaced"
			}
			out = append(out, "L"+strconv.Itoa(n+1)+": "+l)
		}
		if len(out) >= start {
			a.Map = append(a.Map, Segment{Part: part, StartLine: start, EndLine: len(out)})
		}
		a.Units = append(a.Units, u)
		if truncated {
			break
		}
	}
	if truncated {
		a.Units = append(a.Units, Unit{Part: fmt.Sprintf("lines:%d-%d", max+1, len(lines)), Status: "failed", Reason: "max_lines_reached"})
	}
	a.Text = strings.Join(out, "\n")
	return nil
}

// ---- remote adapters (ocr, audio-transcript) ----

// RemoteURL returns the operator-approved endpoint for a remote adapter, or "". Remote adapters send the
// document's bytes to that endpoint, so they exist only when the operator configures one; they are
// reported with local=false.
func RemoteURL(adapter string) string {
	switch adapter {
	case "ocr":
		return strings.TrimSpace(os.Getenv("GW_ADAPTER_OCR_URL"))
	case "audio-transcript":
		return strings.TrimSpace(os.Getenv("GW_ADAPTER_AUDIO_URL"))
	}
	return ""
}

type remoteUnit struct {
	Page   int    `json:"page"`
	Part   string `json:"part"`
	Status string `json:"status"`
	Reason string `json:"reason"`
	Text   string `json:"text"`
}

// extractRemote posts the bytes to the approved endpoint and maps its answer into units. The endpoint's
// text is untrusted like any other. A transport failure, a non-200 answer, an unreadable body or an empty
// unit list fail the whole derivation: nothing partial is presented as complete.
func extractRemote(ctx context.Context, adapter string, data []byte, params map[string]any, a *Artifact) error {
	url := RemoteURL(adapter)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(data))
	if err != nil {
		return fmt.Errorf("%s endpoint is misconfigured", adapter)
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	if l, ok := params["language"].(string); ok {
		req.Header.Set("X-Language", l)
	}
	client := &http.Client{Timeout: 5 * time.Minute, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("%s endpoint unavailable", adapter)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s endpoint answered %d", adapter, resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20+1))
	if err != nil || len(body) > 16<<20 {
		return fmt.Errorf("%s endpoint answer unreadable or too large", adapter)
	}
	var res struct {
		Units []remoteUnit `json:"units"`
	}
	if json.Unmarshal(body, &res) != nil || len(res.Units) == 0 {
		return fmt.Errorf("%s endpoint answer is not a unit list", adapter)
	}
	var buf lineBuf
	for i, u := range res.Units {
		if u.Status != "ok" && u.Status != "empty" && u.Status != "failed" {
			return fmt.Errorf("%s endpoint answer has an unknown unit status", adapter)
		}
		unit := Unit{Page: u.Page, Part: u.Part, Status: u.Status, Reason: u.Reason}
		if unit.Page == 0 && unit.Part == "" {
			unit.Part = "unit:" + strconv.Itoa(i+1)
		}
		start := len(buf.lines) + 1
		if strings.TrimSpace(u.Text) != "" {
			for _, l := range strings.Split(u.Text, "\n") {
				buf.add(l)
			}
			a.Map = append(a.Map, Segment{Page: u.Page, Part: unit.Part, StartLine: start, EndLine: len(buf.lines)})
		} else if unit.Status == "ok" {
			unit.Status, unit.Reason = "empty", "no_text_returned"
		}
		a.Units = append(a.Units, unit)
	}
	a.Text = strings.Join(buf.lines, "\n")
	return nil
}
