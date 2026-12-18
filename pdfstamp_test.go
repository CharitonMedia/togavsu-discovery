package discovery

import (
	"bytes"
	"context"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/CharitonMedia/togavsu-discovery/internal/pdffixture"
	"github.com/CharitonMedia/togavsu-discovery/internal/pdfstamp"
)

func pdfText(t *testing.T, pdf []byte) string {
	t.Helper()
	s, err := pdfstamp.Text(context.Background(), pdf)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func pdfSizes(t *testing.T, pdf []byte) []pdfstamp.Size {
	t.Helper()
	s, err := pdfstamp.PageSizes(context.Background(), pdf)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestStampPDFPreservesPagesAndText(t *testing.T) {
	orig := pdffixture.Build(pdffixture.Embedded("Page One Evidence"), pdffixture.Page{W: 792, H: 612, Lines: []string{"Page Two Evidence"}, Embedded: true})
	if !bytes.Contains(orig, []byte("/FontFile2")) || !bytes.Contains(orig, []byte("/FlateDecode")) {
		t.Fatal("fixture must embed a font in FlateDecode streams")
	}
	keep := append([]byte(nil), orig...)
	out, err := stampPDF(context.Background(), orig, "EXHIBIT 1")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(out, []byte("%PDF")) || bytes.Equal(out, orig) {
		t.Fatal("expected a new PDF")
	}
	if !bytes.Equal(orig, keep) {
		t.Fatal("original mutated")
	}
	if n, err := pdfstamp.EmbeddedFonts(context.Background(), out); err != nil || n != 1 {
		t.Fatalf("embedded fonts %d, %v", n, err)
	}
	if before, after := pdfSizes(t, orig), pdfSizes(t, out); len(after) != 2 || !reflect.DeepEqual(before, after) {
		t.Fatalf("pages or sizes changed: %v -> %v", before, after)
	}
	text := pdfText(t, out)
	for _, want := range []string{"Page One Evidence", "Page Two Evidence", "EXHIBIT 1"} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing %q in %q", want, text)
		}
	}
}

func TestStampPDFFailureIsClear(t *testing.T) {
	if _, err := stampPDF(context.Background(), []byte("not-a-pdf"), "EXHIBIT 1"); err == nil || !strings.Contains(err.Error(), "not a PDF") {
		t.Fatalf("want a not-a-PDF error, got %v", err)
	}
	for _, label := range []string{"", "   "} {
		if _, err := stampPDF(context.Background(), []byte("%PDF"), label); err == nil || !strings.Contains(err.Error(), "exhibit label is required") {
			t.Fatalf("want empty-label refusal for %q, got %v", label, err)
		}
	}
}

func TestStampPDFBatesAcrossFiles(t *testing.T) {
	inputs := [][]byte{
		pdffixture.Build(pdffixture.Embedded("Page One Evidence"), pdffixture.Embedded("Page Two Evidence")),
		pdffixture.Build(pdffixture.Letter("Letter Page"), pdffixture.Landscape("Landscape Page")),
		pdffixture.Build(pdffixture.Scan()),
	}
	out, ranges, next, err := stampPDFBatesMulti(context.Background(), inputs, "PROD", 1)
	if err != nil {
		t.Fatal(err)
	}
	want := []BatesRange{{First: 1, Last: 2, Pages: 2}, {First: 3, Last: 4, Pages: 2}, {First: 5, Last: 5, Pages: 1}}
	if next != 6 || !reflect.DeepEqual(ranges, want) {
		t.Fatalf("next=%d ranges=%v", next, ranges)
	}
	for i, br := range ranges {
		if !reflect.DeepEqual(pdfSizes(t, inputs[i]), pdfSizes(t, out[i])) {
			t.Fatalf("file %d sizes changed", i)
		}
		text := pdfText(t, out[i])
		for n := br.First; n <= br.Last; n++ {
			if label := formatBatesNumber("PROD", n); !strings.Contains(text, label) {
				t.Fatalf("file %d missing %s in %q", i, label, text)
			}
		}
	}
	if text := pdfText(t, out[1]); !strings.Contains(text, "Letter Page") || !strings.Contains(text, "Landscape Page") {
		t.Fatalf("mixed-size text lost: %q", text)
	}
}

func TestStampAndBatesCommittedProducerPDFs(t *testing.T) {
	fixtures := []struct {
		path string
		text []string // extractable original text that must survive stamping
	}{
		{"testdata/objstm_xrefstream.pdf", []string{"Object Stream Fixture Page"}},
		{"testdata/incremental_update.pdf", []string{"Incremental Updated Page"}},
		{"testdata/scanner_image_page.pdf", nil}, // image-only page: no extractable text
	}
	var inputs [][]byte
	for _, fx := range fixtures {
		raw, err := os.ReadFile(fx.path)
		if err != nil {
			t.Fatal(err)
		}
		inputs = append(inputs, raw)
		out, err := stampPDF(context.Background(), raw, "EXHIBIT Z")
		if err != nil {
			t.Fatalf("stamp %s: %v", fx.path, err)
		}
		if !reflect.DeepEqual(pdfSizes(t, raw), pdfSizes(t, out)) {
			t.Fatalf("%s pages or sizes changed", fx.path)
		}
		text := pdfText(t, out)
		for _, want := range append([]string{"EXHIBIT Z"}, fx.text...) {
			if !strings.Contains(text, want) {
				t.Fatalf("%s missing %q in %q", fx.path, want, text)
			}
		}
	}
	stamped, ranges, next, err := stampPDFBatesMulti(context.Background(), inputs, "FIX", 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(stamped) != 3 || len(ranges) != 3 || next != 4 {
		t.Fatalf("bates len/next stamped=%d ranges=%d next=%d", len(stamped), len(ranges), next)
	}
	for i, br := range ranges {
		if !reflect.DeepEqual(pdfSizes(t, inputs[i]), pdfSizes(t, stamped[i])) {
			t.Fatalf("bates fixture %d pages or sizes changed", i)
		}
		text := pdfText(t, stamped[i])
		for _, want := range append([]string{formatBatesNumber("FIX", br.First)}, fixtures[i].text...) {
			if !strings.Contains(text, want) {
				t.Fatalf("bates fixture %d missing %q in %q", i, want, text)
			}
		}
	}
}

func TestBuildDOCXRoundTrip(t *testing.T) {
	raw := buildDOCX([]string{"Caption line", "Firm final answer.", "Subject to and without waiving the foregoing objection, Petitioner states:"})
	if !bytes.HasPrefix(raw, []byte("PK")) {
		t.Fatal("not a zip/docx")
	}
	text := docxPlainText(raw)
	for _, want := range []string{"Caption line", "Firm final answer.", "Petitioner"} {
		if !bytes.Contains([]byte(text), []byte(want)) {
			t.Fatalf("missing %q in %q", want, text)
		}
	}
}
