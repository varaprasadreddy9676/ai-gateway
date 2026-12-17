// Package docadapt turns source documents into normalized text artifacts while keeping lineage back to
// the original: which page or cell each piece of text came from, which adapter revision produced it, and
// which pages could not be read. Adapters run locally and never execute anything found in a document;
// document text is data (the artifact is marked untrusted), not instructions.
package docadapt

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/csv"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"path"
	"sort"
	"strconv"
	"strings"

	"rsc.io/pdf"
)

type Info struct {
	Name           string            `json:"name"`
	Revision       string            `json:"revision"`
	Accepts        []string          `json:"accepts"` // file extensions
	Outputs        []string          `json:"outputs"`
	Available      bool              `json:"available"`
	Local          bool              `json:"local"`
	Limits         map[string]any    `json:"limits"`
	Pricing        map[string]string `json:"pricing"`
	Notes          string            `json:"notes,omitempty"`
	ExtensionPoint bool              `json:"extension_point,omitempty"`
}

type Limits struct {
	MaxBytes int64
	MaxPages int
	MaxCells int
}

func DefaultLimits() Limits { return Limits{MaxBytes: 32 << 20, MaxPages: 500, MaxCells: 200000} }

// Segment maps a range of lines of Artifact.Text back to a page or sheet of the source.
type Segment struct {
	Page      int    `json:"page,omitempty"`
	Sheet     string `json:"sheet,omitempty"`
	Part      string `json:"part,omitempty"`
	StartLine int    `json:"start_line"`
	EndLine   int    `json:"end_line"`
}
type Unit struct {
	Page   int    `json:"page,omitempty"`
	Sheet  string `json:"sheet,omitempty"`
	Part   string `json:"part,omitempty"`
	Status string `json:"status"` // ok | empty | failed
	Reason string `json:"reason,omitempty"`
}
type Cell struct {
	Sheet string `json:"sheet"`
	Ref   string `json:"ref"`
	Value string `json:"value"`
}

type Artifact struct {
	Adapter         string         `json:"adapter"`
	AdapterRevision string         `json:"adapter_revision"`
	SourceSHA256    string         `json:"source_sha256"`
	Parameters      map[string]any `json:"parameters"`
	Representation  string         `json:"representation"`
	UntrustedText   bool           `json:"untrusted_content"`
	Text            string         `json:"text"`
	Map             []Segment      `json:"map"`
	Units           []Unit         `json:"units"`
	Cells           []Cell         `json:"cells,omitempty"`
	// Complete is false when any unit failed or came back empty; callers must not treat the text as the whole document then.
	Complete bool `json:"complete"`
}

var ErrTooLarge = errors.New("document exceeds the adapter limit")
var ErrUnsupported = errors.New("no adapter accepts this input")

func Registry() []Info {
	lim := DefaultLimits()
	l := map[string]any{"max_bytes": lim.MaxBytes, "max_pages": lim.MaxPages, "max_cells": lim.MaxCells}
	free := map[string]string{"model": "free", "note": "runs locally inside the gateway process"}
	return []Info{
		{Name: "pdf-text", Revision: "1", Accepts: []string{".pdf"}, Outputs: []string{"text+page-map"}, Available: true, Local: true, Limits: l, Pricing: free, Notes: "Text layer only. Pages without one are reported empty (likely scanned); there is no OCR."},
		{Name: "csv", Revision: "1", Accepts: []string{".csv"}, Outputs: []string{"text+cell-map"}, Available: true, Local: true, Limits: l, Pricing: free},
		{Name: "xlsx", Revision: "1", Accepts: []string{".xlsx"}, Outputs: []string{"text+cell-map"}, Available: true, Local: true, Limits: l, Pricing: free, Notes: "Cell values as stored; formulas are not evaluated, only their cached values are read."},
		{Name: "docx", Revision: "1", Accepts: []string{".docx"}, Outputs: []string{"text+part-map"}, Available: true, Local: true, Limits: l, Pricing: free, Notes: "Body paragraphs and tables (map parts \"body\", \"table:N\"). Headers, footers, comments, text boxes and embedded images are not read; an images-only document is reported images_only_requires_ocr. Legacy or password-protected files are reported failed."},
		remoteInfo("ocr", []string{".png", ".jpg", ".jpeg", ".tif", ".pdf"}, l, "Sends the document to the operator-approved OCR endpoint (GW_ADAPTER_OCR_URL)."),
		remoteInfo("audio-transcript", []string{".wav", ".mp3"}, l, "Sends the audio to the operator-approved transcription endpoint (GW_ADAPTER_AUDIO_URL); parts carry the time ranges the endpoint reports."),
		{Name: "log", Revision: "1", Accepts: []string{".log"}, Outputs: []string{"text+line-map"}, Available: true, Local: true, Limits: l, Pricing: free, Notes: "Lines are numbered L<n>; chunks of 1000 lines are units. Binary content and invalid UTF-8 are reported, not hidden."},
	}
}

// remoteInfo describes a remote adapter. It is available only when the operator configured an endpoint,
// and it is never local: the document leaves the gateway process.
func remoteInfo(name string, accepts []string, l map[string]any, note string) Info {
	url := RemoteURL(name)
	i := Info{Name: name, Revision: "1", Accepts: accepts, Outputs: []string{"text+part-map"}, Available: url != "", Local: false, Limits: l,
		Pricing: map[string]string{"model": "operator-defined", "note": "the document is sent to the operator-configured endpoint; cost and retention are that endpoint's"}, Notes: note}
	if url == "" {
		i.ExtensionPoint = true
		i.Notes = "Not configured. " + note
	}
	return i
}

// ForPath picks the available adapter for a file name.
func ForPath(name string) (string, bool) {
	ext := strings.ToLower(path.Ext(name))
	for _, i := range Registry() {
		if !i.Available {
			continue
		}
		for _, a := range i.Accepts {
			if a == ext {
				return i.Name, true
			}
		}
	}
	return "", false
}

func Revision(adapter string) (string, bool) {
	for _, i := range Registry() {
		if i.Name == adapter && i.Available {
			return i.Revision, true
		}
	}
	return "", false
}

// Extract runs the named adapter. It honours ctx between units of work, so a deadline stops a long document.
func Extract(ctx context.Context, adapter string, data []byte, lim Limits) (Artifact, error) {
	return ExtractWith(ctx, adapter, data, lim, nil)
}

// ExtractWith is Extract with caller parameters, which must already be normalized by NormalizeParams.
func ExtractWith(ctx context.Context, adapter string, data []byte, lim Limits, params map[string]any) (Artifact, error) {
	if int64(len(data)) > lim.MaxBytes {
		return Artifact{}, ErrTooLarge
	}
	rev, ok := Revision(adapter)
	if !ok {
		return Artifact{}, ErrUnsupported
	}
	a := Artifact{Adapter: adapter, AdapterRevision: rev, Parameters: normalizedOrEmpty(params), Representation: "text", UntrustedText: true, Map: []Segment{}, Units: []Unit{}}
	var err error
	switch adapter {
	case "pdf-text":
		err = extractPDF(ctx, data, lim, params, &a)
	case "csv":
		err = extractCSV(data, lim, params, &a)
	case "xlsx":
		err = extractXLSX(ctx, data, lim, params, &a)
	case "docx":
		err = extractDOCX(ctx, data, lim, params, &a)
	case "log":
		err = extractLog(ctx, data, params, &a)
	case "ocr", "audio-transcript":
		err = extractRemote(ctx, adapter, data, params, &a)
	}
	if err != nil {
		return Artifact{}, err
	}
	a.Complete = len(a.Units) > 0
	for _, u := range a.Units {
		if u.Status != "ok" {
			a.Complete = false
		}
	}
	return a, nil
}

type lineBuf struct {
	lines []string
}

func (b *lineBuf) add(s string) int { b.lines = append(b.lines, s); return len(b.lines) }

func extractPDF(ctx context.Context, data []byte, lim Limits, params map[string]any, a *Artifact) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("pdf could not be parsed")
		}
	}()
	r, e := pdf.NewReader(bytes.NewReader(data), int64(len(data)))
	if e != nil {
		return fmt.Errorf("pdf could not be parsed")
	}
	n := r.NumPage()
	first, last := 1, n
	if f := intParam(params, "first_page"); f > 0 {
		first = f
	}
	if l := intParam(params, "last_page"); l > 0 && l < last {
		last = l
	}
	if last-first+1 > lim.MaxPages {
		return ErrTooLarge
	}
	var buf lineBuf
	for i := first; i <= last; i++ {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		text, perr := pdfPage(r, i)
		u := Unit{Page: i, Status: "ok"}
		start := len(buf.lines) + 1
		switch {
		case perr != nil:
			u.Status, u.Reason = "failed", "page_unreadable"
		case strings.TrimSpace(text) == "":
			u.Status, u.Reason = "empty", "no_text_layer"
		default:
			for _, l := range strings.Split(text, "\n") {
				buf.add(l)
			}
			a.Map = append(a.Map, Segment{Page: i, StartLine: start, EndLine: len(buf.lines)})
		}
		a.Units = append(a.Units, u)
	}
	a.Text = strings.Join(buf.lines, "\n")
	return nil
}

func pdfPage(r *pdf.Reader, i int) (text string, err error) {
	defer func() {
		if rec := recover(); rec != nil {
			err = fmt.Errorf("page panic")
		}
	}()
	p := r.Page(i)
	if p.V.IsNull() {
		return "", fmt.Errorf("null page")
	}
	items := p.Content().Text
	sort.SliceStable(items, func(x, y int) bool {
		if d := items[x].Y - items[y].Y; d > 1 || d < -1 {
			return items[x].Y > items[y].Y
		}
		return items[x].X < items[y].X
	})
	var sb strings.Builder
	var prev pdf.Text
	first := true
	for _, t := range items {
		if !first {
			if d := prev.Y - t.Y; d > 1 || d < -1 {
				sb.WriteByte('\n')
			} else if t.S == " " {
				sb.WriteByte(' ')
				prev = t
				continue
			} else if gap := t.X - (prev.X + prev.W); prev.S != " " && gap > 0.2*t.FontSize {
				sb.WriteByte(' ')
			}
		}
		first = false
		prev = t
		sb.WriteString(t.S)
	}
	return sb.String(), nil
}

func colName(i int) string {
	s := ""
	for i++; i > 0; i = (i - 1) / 26 {
		s = string(rune('A'+(i-1)%26)) + s
	}
	return s
}

func extractCSV(data []byte, lim Limits, params map[string]any, a *Artifact) error {
	cr := csv.NewReader(bytes.NewReader(data))
	if d, ok := params["delimiter"].(string); ok {
		cr.Comma = []rune(d)[0]
	}
	cr.FieldsPerRecord = -1
	recs, err := cr.ReadAll()
	if err != nil {
		a.Units = append(a.Units, Unit{Sheet: "csv", Status: "failed", Reason: "csv_unparseable"})
		return nil
	}
	var buf lineBuf
	for r, rec := range recs {
		for c, v := range rec {
			if v == "" {
				continue
			}
			if len(a.Cells) >= lim.MaxCells {
				return ErrTooLarge
			}
			ref := colName(c) + strconv.Itoa(r+1)
			a.Cells = append(a.Cells, Cell{Sheet: "csv", Ref: ref, Value: v})
			buf.add(ref + ": " + v)
		}
	}
	a.Text = strings.Join(buf.lines, "\n")
	if len(buf.lines) > 0 {
		a.Map = append(a.Map, Segment{Sheet: "csv", StartLine: 1, EndLine: len(buf.lines)})
	}
	st := Unit{Sheet: "csv", Status: "ok"}
	if len(buf.lines) == 0 {
		st.Status, st.Reason = "empty", "no_cells"
	}
	a.Units = append(a.Units, st)
	return nil
}

func readZipFile(f *zip.File) ([]byte, error) {
	rc, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	b, err := io.ReadAll(io.LimitReader(rc, 64<<20+1))
	if err == nil && len(b) > 64<<20 {
		return nil, ErrTooLarge
	}
	return b, err
}

func extractXLSX(ctx context.Context, data []byte, lim Limits, params map[string]any, a *Artifact) error {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return fmt.Errorf("xlsx could not be parsed")
	}
	files := map[string]*zip.File{}
	for _, f := range zr.File {
		files[f.Name] = f
	}
	var shared []string
	if f := files["xl/sharedStrings.xml"]; f != nil {
		b, err := readZipFile(f)
		if err != nil {
			return err
		}
		var sst struct {
			SI []struct {
				T string `xml:"t"`
				R []struct {
					T string `xml:"t"`
				} `xml:"r"`
			} `xml:"si"`
		}
		if xml.Unmarshal(b, &sst) != nil {
			return fmt.Errorf("xlsx shared strings unreadable")
		}
		for _, si := range sst.SI {
			s := si.T
			for _, r := range si.R {
				s += r.T
			}
			shared = append(shared, s)
		}
	}
	wbF, relF := files["xl/workbook.xml"], files["xl/_rels/workbook.xml.rels"]
	if wbF == nil || relF == nil {
		return fmt.Errorf("xlsx workbook missing")
	}
	wbB, _ := readZipFile(wbF)
	relB, _ := readZipFile(relF)
	var wb struct {
		Sheets []struct {
			Name string `xml:"name,attr"`
			RID  string `xml:"id,attr"`
		} `xml:"sheets>sheet"`
	}
	var rels struct {
		R []struct {
			ID     string `xml:"Id,attr"`
			Target string `xml:"Target,attr"`
		} `xml:"Relationship"`
	}
	if xml.Unmarshal(wbB, &wb) != nil || xml.Unmarshal(relB, &rels) != nil {
		return fmt.Errorf("xlsx workbook unreadable")
	}
	target := map[string]string{}
	for _, r := range rels.R {
		target[r.ID] = strings.TrimPrefix(path.Join("xl", r.Target), "/")
		if strings.HasPrefix(r.Target, "/") {
			target[r.ID] = strings.TrimPrefix(r.Target, "/")
		}
	}
	sheets := wb.Sheets
	if want, ok := params["sheets"].([]string); ok {
		sheets = sheets[:0:0]
		for _, name := range want {
			found := false
			for _, sh := range wb.Sheets {
				if sh.Name == name {
					sheets, found = append(sheets, sh), true
				}
			}
			if !found {
				a.Units = append(a.Units, Unit{Sheet: name, Status: "failed", Reason: "sheet_not_found"})
			}
		}
	}
	var buf lineBuf
	for _, sh := range sheets {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		u := Unit{Sheet: sh.Name, Status: "ok"}
		f := files[target[sh.RID]]
		if f == nil {
			u.Status, u.Reason = "failed", "sheet_missing"
			a.Units = append(a.Units, u)
			continue
		}
		b, err := readZipFile(f)
		if err != nil {
			if errors.Is(err, ErrTooLarge) {
				return err
			}
			u.Status, u.Reason = "failed", "sheet_unreadable"
			a.Units = append(a.Units, u)
			continue
		}
		var ws struct {
			Rows []struct {
				Cells []struct {
					R  string `xml:"r,attr"`
					T  string `xml:"t,attr"`
					V  string `xml:"v"`
					IS struct {
						T string `xml:"t"`
					} `xml:"is"`
				} `xml:"c"`
			} `xml:"sheetData>row"`
		}
		if xml.Unmarshal(b, &ws) != nil {
			u.Status, u.Reason = "failed", "sheet_unreadable"
			a.Units = append(a.Units, u)
			continue
		}
		start := len(buf.lines) + 1
		for _, row := range ws.Rows {
			for _, c := range row.Cells {
				val := c.V
				switch c.T {
				case "s":
					if i, e := strconv.Atoi(c.V); e == nil && i >= 0 && i < len(shared) {
						val = shared[i]
					} else {
						continue
					}
				case "inlineStr":
					val = c.IS.T
				}
				if val == "" {
					continue
				}
				if len(a.Cells) >= lim.MaxCells {
					return ErrTooLarge
				}
				a.Cells = append(a.Cells, Cell{Sheet: sh.Name, Ref: c.R, Value: val})
				buf.add(sh.Name + "!" + c.R + ": " + val)
			}
		}
		if len(buf.lines) >= start {
			a.Map = append(a.Map, Segment{Sheet: sh.Name, StartLine: start, EndLine: len(buf.lines)})
		} else {
			u.Status, u.Reason = "empty", "no_cells"
		}
		a.Units = append(a.Units, u)
	}
	a.Text = strings.Join(buf.lines, "\n")
	return nil
}

func normalizedOrEmpty(p map[string]any) map[string]any {
	if p == nil {
		return map[string]any{}
	}
	return p
}
