package acceptance

import (
	"bytes"
	"context"
	"testing"

	"github.com/CharitonMedia/togavsu-discovery/internal/pdffixture"
	"github.com/CharitonMedia/togavsu-discovery/internal/pdfstamp"
)

// PDFs for the acceptance suite are written in Go (internal/pdffixture) and read back
// with the module's own pure-Go reader (internal/pdfstamp). No outside program is needed.

func minimalPDF() []byte {
	return pdffixture.Build(pdffixture.Letter())
}

// multiPagePDF is two pages in an embedded TrueType font with FlateDecode streams, the
// way word processors save documents.
func multiPagePDF(t *testing.T) []byte {
	t.Helper()
	b := pdffixture.Build(pdffixture.Embedded("Page One Evidence"), pdffixture.Embedded("Page Two Evidence"))
	if !bytes.Contains(b, []byte("/FontFile2")) || !bytes.Contains(b, []byte("/FlateDecode")) {
		t.Fatal("fixture must embed a font in FlateDecode streams")
	}
	return b
}

func mixedPageSizePDF(t *testing.T) []byte {
	t.Helper()
	return pdffixture.Build(pdffixture.Letter("Letter Page"), pdffixture.Landscape("Landscape Page"))
}

func scanImagePDF(t *testing.T) []byte {
	t.Helper()
	return pdffixture.Build(pdffixture.Scan())
}

func pdfTextBytes(t *testing.T, pdf []byte) string {
	t.Helper()
	s, err := pdfstamp.Text(context.Background(), pdf)
	if err != nil {
		t.Fatalf("read PDF text: %v", err)
	}
	return s
}

func pdfPageCount(t *testing.T, pdf []byte) int {
	t.Helper()
	n, err := pdfstamp.PageCount(context.Background(), pdf)
	if err != nil {
		t.Fatalf("read PDF page count: %v", err)
	}
	return n
}
