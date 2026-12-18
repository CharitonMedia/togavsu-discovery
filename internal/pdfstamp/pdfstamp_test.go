package pdfstamp

import (
	"bytes"
	"context"
	"os"
	"strings"
	"testing"

	"github.com/CharitonMedia/togavsu-discovery/internal/pdffixture"
)

func text(t *testing.T, pdf []byte) string {
	t.Helper()
	s, err := Text(context.Background(), pdf)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func pages(t *testing.T, pdf []byte) int {
	t.Helper()
	n, err := PageCount(context.Background(), pdf)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func TestLabelKeepsPagesAndText(t *testing.T) {
	orig := pdffixture.Build(pdffixture.Letter("Page One Evidence"), pdffixture.Landscape("Page Two (Evidence)"))
	keep := append([]byte(nil), orig...)
	out, err := Label(context.Background(), orig, "EXHIBIT 1", 12)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(orig, keep) {
		t.Fatal("original changed")
	}
	if pages(t, out) != 2 {
		t.Fatalf("pages %d", pages(t, out))
	}
	got := text(t, out)
	for _, want := range []string{"Page One Evidence", "Page Two (Evidence)", "EXHIBIT 1"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in %q", want, got)
		}
	}
	if strings.Count(got, "EXHIBIT 1") != 2 {
		t.Fatalf("want the label on both pages: %q", got)
	}
}

func TestLabelRefusals(t *testing.T) {
	if _, err := Label(context.Background(), pdffixture.Build(pdffixture.Letter("x")), "  ", 12); err == nil || !strings.Contains(err.Error(), "exhibit label is required") {
		t.Fatalf("blank label: %v", err)
	}
	if _, err := Label(context.Background(), []byte("not-a-pdf"), "EXHIBIT 1", 12); err == nil || !strings.Contains(err.Error(), "not a PDF") {
		t.Fatalf("not a PDF: %v", err)
	}
}

func TestLabelPercentAndBackslashStayLiteral(t *testing.T) {
	out, err := Label(context.Background(), pdffixture.Build(pdffixture.Letter("x")), `EX 100% \p`, 12)
	if err != nil {
		t.Fatal(err)
	}
	if got := text(t, out); !strings.Contains(got, `EX 100% \p`) {
		t.Fatalf("label changed: %q", got)
	}
}

func TestBatesAcrossFiles(t *testing.T) {
	a := pdffixture.Build(pdffixture.Letter("Page One Evidence"), pdffixture.Letter("Page Two Evidence"))
	b := pdffixture.Build(pdffixture.Letter("Letter Page"), pdffixture.Landscape("Landscape Page"))
	c := pdffixture.Build(pdffixture.Scan())
	out, ranges, next, err := Bates(context.Background(), [][]byte{a, b, c}, "PROD", 1, 4, 12)
	if err != nil {
		t.Fatal(err)
	}
	want := []Range{{1, 2, 2}, {3, 4, 2}, {5, 5, 1}}
	if next != 6 || len(out) != 3 {
		t.Fatalf("next %d files %d", next, len(out))
	}
	for i, r := range ranges {
		if r != want[i] {
			t.Fatalf("file %d range %+v want %+v", i, r, want[i])
		}
		got := text(t, out[i])
		for n := r.First; n <= r.Last; n++ {
			if !strings.Contains(got, Number("PROD", n, 4)) {
				t.Fatalf("file %d missing %s: %q", i, Number("PROD", n, 4), got)
			}
		}
	}
	if got := text(t, out[1]); !strings.Contains(got, "Letter Page") || !strings.Contains(got, "Landscape Page") {
		t.Fatalf("text lost: %q", got)
	}
	// Each page carries only its own number.
	first := strings.Split(text(t, out[0]), "\f")
	if !strings.Contains(first[0], "PROD0001") || strings.Contains(first[0], "PROD0002") || !strings.Contains(first[1], "PROD0002") {
		t.Fatalf("per-page numbers wrong: %q", first)
	}
}

func TestBatesRefusals(t *testing.T) {
	ctx := context.Background()
	one := [][]byte{pdffixture.Build(pdffixture.Letter("x"))}
	if _, _, _, err := Bates(ctx, nil, "P", 1, 4, 12); err == nil {
		t.Fatal("no files accepted")
	}
	if _, _, _, err := Bates(ctx, one, "P", 0, 4, 12); err == nil || !strings.Contains(err.Error(), "at least 1") {
		t.Fatalf("start 0: %v", err)
	}
	if _, _, _, err := Bates(ctx, one, " ", 1, 4, 12); err == nil || !strings.Contains(err.Error(), "prefix is required") {
		t.Fatalf("blank prefix: %v", err)
	}
	if _, _, _, err := Bates(ctx, append(one, []byte("junk")), "P", 1, 4, 12); err == nil || !strings.Contains(err.Error(), "file 2") {
		t.Fatalf("bad second file: %v", err)
	}
}

// The committed producer fixtures (object streams with an xref stream, an incremental
// update, a scanner image page) stamp without losing pages or text.
func TestCommittedProducerPDFs(t *testing.T) {
	for _, fx := range []struct {
		path string
		text string
	}{
		{"../../testdata/objstm_xrefstream.pdf", "Object Stream Fixture Page"},
		{"../../testdata/incremental_update.pdf", "Incremental Updated Page"},
		{"../../testdata/scanner_image_page.pdf", ""},
	} {
		raw, err := os.ReadFile(fx.path)
		if err != nil {
			t.Fatal(err)
		}
		out, err := Label(context.Background(), raw, "EXHIBIT Z", 12)
		if err != nil {
			t.Fatalf("%s: %v", fx.path, err)
		}
		if pages(t, out) != pages(t, raw) {
			t.Fatalf("%s pages changed", fx.path)
		}
		got := text(t, out)
		if !strings.Contains(got, "EXHIBIT Z") || !strings.Contains(got, fx.text) {
			t.Fatalf("%s text %q", fx.path, got)
		}
	}
}

// Text reports only what a page draws: a form XObject that sits in the resources but is
// never drawn with Do adds nothing, so a stamp that is never drawn fails the checks.
func TestTextSkipsUndrawnForms(t *testing.T) {
	pdf := pdffixture.Build(pdffixture.Page{W: 612, H: 792, Lines: []string{"Shown"}, Undrawn: "HIDDEN"})
	got := text(t, pdf)
	if !strings.Contains(got, "Shown") || strings.Contains(got, "HIDDEN") {
		t.Fatalf("text %q", got)
	}
	out, err := Label(context.Background(), pdf, "EXHIBIT 2", 12)
	if err != nil {
		t.Fatal(err)
	}
	if got := text(t, out); !strings.Contains(got, "EXHIBIT 2") || strings.Contains(got, "HIDDEN") {
		t.Fatalf("stamped text %q", got)
	}
}

// Word-processor PDFs embed their fonts; stamping keeps the embedded font and its text.
func TestLabelAndBatesKeepEmbeddedFonts(t *testing.T) {
	orig := pdffixture.Build(pdffixture.Embedded("Page One Evidence"), pdffixture.Embedded("Page Two Evidence"))
	if !bytes.Contains(orig, []byte("/FontFile2")) || !bytes.Contains(orig, []byte("/FlateDecode")) {
		t.Fatal("fixture must embed a TrueType font in FlateDecode streams")
	}
	label, err := Label(context.Background(), orig, "EXHIBIT 1", 12)
	if err != nil {
		t.Fatal(err)
	}
	bates, _, _, err := Bates(context.Background(), [][]byte{orig}, "PROD", 1, 4, 12)
	if err != nil {
		t.Fatal(err)
	}
	for name, out := range map[string][]byte{"label": label, "bates": bates[0]} {
		if n, err := EmbeddedFonts(context.Background(), out); err != nil || n != 1 {
			t.Fatalf("%s: embedded fonts %d, %v", name, n, err)
		}
		got := text(t, out)
		for _, want := range []string{"Page One Evidence", "Page Two Evidence"} {
			if !strings.Contains(got, want) {
				t.Fatalf("%s: lost %q in %q", name, want, got)
			}
		}
	}
}
