package acceptance

import (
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

func multiPagePDF(t *testing.T) []byte {
	t.Helper()
	return pdffixture.Build(pdffixture.Letter("Page One Evidence"), pdffixture.Letter("Page Two Evidence"))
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
