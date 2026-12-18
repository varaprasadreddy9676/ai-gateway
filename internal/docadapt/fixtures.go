package docadapt

import (
	"archive/zip"
	"bytes"
	"fmt"
	"strings"
)

// BuildPDF makes a small text-layer PDF, one page per string; an empty string yields a page with no text
// (what a scanned page looks like to a text extractor). It exists for synthetic test fixtures.
func BuildPDF(pages []string) []byte {
	var objs []string
	objs = append(objs, "<< /Type /Catalog /Pages 2 0 R >>")
	kids := make([]string, len(pages))
	for i := range pages {
		kids[i] = fmt.Sprintf("%d 0 R", 4+i*2)
	}
	objs = append(objs, fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", strings.Join(kids, " "), len(pages)))
	widths := make([]string, 95)
	for i := range widths {
		widths[i] = "556"
	}
	widths[0] = "278"
	objs = append(objs, "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /FirstChar 32 /LastChar 126 /Widths ["+strings.Join(widths, " ")+"] >>")
	for i, t := range pages {
		stream := ""
		if t != "" {
			stream = fmt.Sprintf("BT /F1 12 Tf 72 700 Td (%s) Tj ET", strings.NewReplacer("(", "\\(", ")", "\\)", "\\", "\\\\").Replace(t))
		}
		objs = append(objs, fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 3 0 R >> >> /Contents %d 0 R >>", 5+i*2))
		objs = append(objs, fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(stream), stream))
	}
	var b bytes.Buffer
	b.WriteString("%PDF-1.4\n")
	offs := make([]int, len(objs))
	for i, o := range objs {
		offs[i] = b.Len()
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, o)
	}
	x := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(objs)+1)
	for _, o := range offs {
		fmt.Fprintf(&b, "%010d 00000 n \n", o)
	}
	fmt.Fprintf(&b, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objs)+1, x)
	return b.Bytes()
}

// BuildXLSX makes a one-workbook file: sheets maps sheet name to rows of cell values (strings are
// stored as shared strings, numbers as numbers). Synthetic test fixtures only.
func BuildXLSX(names []string, sheets map[string][][]any) []byte {
	var shared []string
	idx := map[string]int{}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	add := func(name, body string) {
		w, _ := zw.Create(name)
		_, _ = w.Write([]byte(body))
	}
	var wbSheets, rels strings.Builder
	for i, n := range names {
		fmt.Fprintf(&wbSheets, `<sheet name="%s" sheetId="%d" r:id="rId%d"/>`, n, i+1, i+1)
		fmt.Fprintf(&rels, `<Relationship Id="rId%d" Target="worksheets/sheet%d.xml"/>`, i+1, i+1)
		var rows strings.Builder
		for r, row := range sheets[n] {
			fmt.Fprintf(&rows, `<row r="%d">`, r+1)
			for c, v := range row {
				ref := colName(c) + fmt.Sprint(r+1)
				switch t := v.(type) {
				case string:
					j, ok := idx[t]
					if !ok {
						j = len(shared)
						idx[t] = j
						shared = append(shared, t)
					}
					fmt.Fprintf(&rows, `<c r="%s" t="s"><v>%d</v></c>`, ref, j)
				default:
					fmt.Fprintf(&rows, `<c r="%s"><v>%v</v></c>`, ref, t)
				}
			}
			rows.WriteString(`</row>`)
		}
		add(fmt.Sprintf("xl/worksheets/sheet%d.xml", i+1), `<worksheet><sheetData>`+rows.String()+`</sheetData></worksheet>`)
	}
	add("xl/workbook.xml", `<workbook xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><sheets>`+wbSheets.String()+`</sheets></workbook>`)
	add("xl/_rels/workbook.xml.rels", `<Relationships>`+rels.String()+`</Relationships>`)
	var sst strings.Builder
	for _, s := range shared {
		sst.WriteString(`<si><t>` + strings.NewReplacer("&", "&amp;", "<", "&lt;").Replace(s) + `</t></si>`)
	}
	add("xl/sharedStrings.xml", `<sst>`+sst.String()+`</sst>`)
	_ = zw.Close()
	return buf.Bytes()
}

// BuildDOCX makes a minimal word-processing file: body paragraphs, then tables (rows of cell text), and
// optionally an embedded image part. Synthetic test fixtures only.
func BuildDOCX(paragraphs []string, tables [][][]string, withImage bool) []byte {
	esc := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")
	var body strings.Builder
	for _, p := range paragraphs {
		fmt.Fprintf(&body, `<w:p><w:r><w:t>%s</w:t></w:r></w:p>`, esc.Replace(p))
	}
	for _, t := range tables {
		body.WriteString(`<w:tbl>`)
		for _, row := range t {
			body.WriteString(`<w:tr>`)
			for _, c := range row {
				fmt.Fprintf(&body, `<w:tc><w:p><w:r><w:t>%s</w:t></w:r></w:p></w:tc>`, esc.Replace(c))
			}
			body.WriteString(`</w:tr>`)
		}
		body.WriteString(`</w:tbl>`)
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, _ := zw.Create("word/document.xml")
	_, _ = w.Write([]byte(`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` + body.String() + `</w:body></w:document>`))
	if withImage {
		m, _ := zw.Create("word/media/image1.png")
		_, _ = m.Write([]byte("\x89PNG-not-really"))
	}
	_ = zw.Close()
	return buf.Bytes()
}

// BuildDOCXWithParts builds a docx whose package also carries header and footer parts.
func BuildDOCXWithParts(paragraphs, headers, footers []string) []byte {
	esc := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")
	const ns = `xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"`
	para := func(ps []string) string {
		var sb strings.Builder
		for _, p := range ps {
			fmt.Fprintf(&sb, `<w:p><w:r><w:t>%s</w:t></w:r></w:p>`, esc.Replace(p))
		}
		return sb.String()
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	put := func(name, body string) {
		w, _ := zw.Create(name)
		_, _ = w.Write([]byte(body))
	}
	put("word/document.xml", `<w:document `+ns+`><w:body>`+para(paragraphs)+`</w:body></w:document>`)
	for i, h := range headers {
		put(fmt.Sprintf("word/header%d.xml", i+1), `<w:hdr `+ns+`>`+para([]string{h})+`</w:hdr>`)
	}
	for i, f := range footers {
		put(fmt.Sprintf("word/footer%d.xml", i+1), `<w:ftr `+ns+`>`+para([]string{f})+`</w:ftr>`)
	}
	_ = zw.Close()
	return buf.Bytes()
}
