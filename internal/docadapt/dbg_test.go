package docadapt

import (
	"bytes"
	"fmt"
	"testing"

	"rsc.io/pdf"
)

func TestDbg(t *testing.T) {
	b := BuildPDF([]string{"ab cd"})
	r, _ := pdf.NewReader(bytes.NewReader(b), int64(len(b)))
	for _, x := range r.Page(1).Content().Text {
		fmt.Printf("%q x=%.2f y=%.2f w=%.2f fs=%.2f\n", x.S, x.X, x.Y, x.W, x.FontSize)
	}
}
