package discovery

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"encoding/json"
	"hash/crc32"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestStampPDFIsPDFWithLabel(t *testing.T) {
	requirePdfcraft(t)
	orig := fixtureBlankPDF(t)
	origCopy := append([]byte(nil), orig...)
	out, err := stampPDF(orig, "EXHIBIT 1")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(out, []byte("%PDF")) {
		t.Fatalf("not a PDF: %q", out[:min(20, len(out))])
	}
	text := pdfcraftText(t, out)
	if !strings.Contains(text, "EXHIBIT 1") {
		t.Fatalf("stamp missing: %q", text)
	}
	if !bytes.Equal(orig, origCopy) {
		t.Fatal("original mutated")
	}
}

func TestStampPDFPreservesPagesAndText(t *testing.T) {
	requirePdfcraft(t)
	orig := fixtureFlateEmbeddedFontPDF(t)
	if !bytes.Contains(orig, []byte("/FlateDecode")) {
		t.Fatal("fixture must use FlateDecode content streams")
	}
	beforePages, beforeSizes := pdfcraftPages(t, orig)
	fonts := pdfcraftFonts(t, orig)
	embedded := false
	for _, f := range fonts {
		if f.Embedded {
			embedded = true
			break
		}
	}
	if !embedded {
		t.Fatalf("fixture must embed a font: %#v", fonts)
	}
	out, err := stampPDF(orig, "EXHIBIT 1")
	if err != nil {
		t.Fatal(err)
	}
	afterPages, afterSizes := pdfcraftPages(t, out)
	if afterPages != beforePages || afterPages != 2 {
		t.Fatalf("pages before=%d after=%d", beforePages, afterPages)
	}
	if !samePageSizes(beforeSizes, afterSizes) {
		t.Fatalf("page sizes changed: before=%v after=%v", beforeSizes, afterSizes)
	}
	text := pdfcraftText(t, out)
	if !strings.Contains(text, "Page One Evidence") || !strings.Contains(text, "Page Two Evidence") {
		t.Fatalf("original text lost: %q", text)
	}
	if !strings.Contains(text, "EXHIBIT 1") {
		t.Fatalf("stamp missing: %q", text)
	}
	if bytes.Equal(orig, out) {
		t.Fatal("expected a derivative")
	}
}

func TestStampPDFBatesAcrossFiles(t *testing.T) {
	requirePdfcraft(t)
	a := fixtureFlateEmbeddedFontPDF(t)
	b := fixtureMixedPageSizePDF(t)
	c := fixtureScanPDF(t)
	inputs := [][]byte{a, b, c}
	out, ranges, next, err := stampPDFBatesMulti(inputs, "PROD", 1)
	if err != nil {
		t.Fatal(err)
	}
	if next != 6 {
		t.Fatalf("next=%d want 6 ranges=%v", next, ranges)
	}
	if len(out) != 3 || len(ranges) != 3 {
		t.Fatalf("len out=%d ranges=%d", len(out), len(ranges))
	}
	want := []BatesRange{{1, 2, 2}, {3, 4, 2}, {5, 5, 1}}
	for i, br := range ranges {
		if br.First != want[i].First || br.Last != want[i].Last || br.Pages != want[i].Pages {
			t.Fatalf("file %d range %#v want %#v", i, br, want[i])
		}
		beforePages, beforeSizes := pdfcraftPages(t, inputs[i])
		afterPages, afterSizes := pdfcraftPages(t, out[i])
		if afterPages != beforePages {
			t.Fatalf("file %d page count %d→%d", i, beforePages, afterPages)
		}
		if !samePageSizes(beforeSizes, afterSizes) {
			t.Fatalf("file %d sizes changed %v→%v", i, beforeSizes, afterSizes)
		}
		text := pdfcraftText(t, out[i])
		for n := br.First; n <= br.Last; n++ {
			label := formatBatesNumber("PROD", n)
			if !strings.Contains(text, label) {
				t.Fatalf("file %d missing %s in %q", i, label, text)
			}
		}
	}
	if !strings.Contains(pdfcraftText(t, out[0]), "Page One Evidence") {
		t.Fatal("file 0 original text lost")
	}
	mixedText := pdfcraftText(t, out[1])
	if !strings.Contains(mixedText, "Letter Page") || !strings.Contains(mixedText, "Landscape Page") {
		t.Fatalf("mixed-size text lost: %q", mixedText)
	}
}

func TestStampPDFFailureIsClear(t *testing.T) {
	requirePdfcraft(t)
	_, err := stampPDF([]byte("not-a-pdf"), "EXHIBIT 1")
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), "pdfcraft") {
		t.Fatalf("want pdfcraft error, got %v", err)
	}
}

func TestStampPDFEmptyLabelRefused(t *testing.T) {
	_, err := stampPDF([]byte("%PDF"), "")
	if err == nil || !strings.Contains(err.Error(), "exhibit label is required") {
		t.Fatalf("want empty-label refusal, got %v", err)
	}
	_, err = stampPDF([]byte("%PDF"), "   ")
	if err == nil || !strings.Contains(err.Error(), "exhibit label is required") {
		t.Fatalf("want whitespace-label refusal, got %v", err)
	}
}

func TestReadInsideJobRootRefusesEscape(t *testing.T) {
	root := t.TempDir()
	outside := filepath.Join(t.TempDir(), "secret.pdf")
	if err := os.WriteFile(outside, []byte("%PDF-escape"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := readInsideJobRoot(root, outside); err == nil || !strings.Contains(err.Error(), "outside job root") {
		t.Fatalf("want outside refusal, got %v", err)
	}
	if _, err := readInsideJobRoot(root, "../"+filepath.Base(outside)); err == nil {
		t.Fatal("expected relative escape refusal")
	}
}

func TestStampAndBatesCommittedProducerPDFs(t *testing.T) {
	requirePdfcraft(t)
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
		if !bytes.HasPrefix(raw, []byte("%PDF")) {
			t.Fatalf("%s not a PDF", fx.path)
		}
		beforePages, beforeSizes := pdfcraftPages(t, raw)
		if beforePages < one {
			t.Fatalf("%s page count %d", fx.path, beforePages)
		}
		origText := pdfcraftText(t, raw)
		for _, want := range fx.text {
			if !strings.Contains(origText, want) {
				t.Fatalf("%s missing extractable text %q in %q", fx.path, want, origText)
			}
		}
		inputs = append(inputs, raw)
		out, err := stampPDF(raw, "EXHIBIT Z")
		if err != nil {
			t.Fatalf("stamp %s: %v", fx.path, err)
		}
		if !bytes.HasPrefix(out, []byte("%PDF")) {
			t.Fatalf("stamp %s not PDF", fx.path)
		}
		afterPages, afterSizes := pdfcraftPages(t, out)
		if afterPages != beforePages {
			t.Fatalf("%s pages %d→%d", fx.path, beforePages, afterPages)
		}
		if !samePageSizes(beforeSizes, afterSizes) {
			t.Fatalf("%s page sizes changed %v→%v", fx.path, beforeSizes, afterSizes)
		}
		text := pdfcraftText(t, out)
		if !strings.Contains(text, "EXHIBIT Z") {
			t.Fatalf("stamp missing on %s: %q", fx.path, text)
		}
		for _, want := range fx.text {
			if !strings.Contains(text, want) {
				t.Fatalf("%s lost original text %q in %q", fx.path, want, text)
			}
		}
	}
	stamped, ranges, next, err := stampPDFBatesMulti(inputs, "FIX", 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(stamped) != 3 || len(ranges) != 3 || next != 4 {
		t.Fatalf("bates len/next stamped=%d ranges=%d next=%d", len(stamped), len(ranges), next)
	}
	for i, br := range ranges {
		beforePages, beforeSizes := pdfcraftPages(t, inputs[i])
		afterPages, afterSizes := pdfcraftPages(t, stamped[i])
		if afterPages != beforePages || !samePageSizes(beforeSizes, afterSizes) {
			t.Fatalf("bates fixture %d pages/sizes %d/%v → %d/%v", i, beforePages, beforeSizes, afterPages, afterSizes)
		}
		text := pdfcraftText(t, stamped[i])
		label := formatBatesNumber("FIX", br.First)
		if !strings.Contains(text, label) {
			t.Fatalf("fixture %d missing %s in %q", i, label, text)
		}
		for _, want := range fixtures[i].text {
			if !strings.Contains(text, want) {
				t.Fatalf("bates fixture %d lost %q in %q", i, want, text)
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

func requirePdfcraft(t *testing.T) {
	t.Helper()
	if _, err := pdfcraftCLI(); err != nil {
		t.Fatalf("pdfcraft-cli required for PDF stamp tests: %v", err)
	}
}

func fixtureBlankPDF(t *testing.T) []byte {
	t.Helper()
	return runFixtureScript(t, []map[string]any{
		{"tool": "doc_create", "args": map[string]any{"from": "blank", "pages": one}},
		{"tool": "doc_save", "args": map[string]any{"doc": one, "path": "out.pdf", "full": true}},
	})
}

func fixtureFlateEmbeddedFontPDF(t *testing.T) []byte {
	t.Helper()
	// Cyrillic forces the bundled Inter face to embed; content streams are FlateDecode.
	return runFixtureScript(t, []map[string]any{
		{"tool": "doc_create", "args": map[string]any{
			"from": "text",
			"text": "Page One Evidence\nПривет\n\fPage Two Evidence\nМир\n",
			"name": "multi",
		}},
		{"tool": "doc_save", "args": map[string]any{"doc": one, "path": "out.pdf", "full": true}},
	})
}

func fixtureMixedPageSizePDF(t *testing.T) []byte {
	t.Helper()
	root := t.TempDir()
	fontSize := float64((one << 3) + (one << 2)) // 12
	runFixtureAt(t, root, []map[string]any{
		{"tool": "doc_create", "args": map[string]any{"from": "blank", "pages": one, "width": 612, "height": 792}},
		{"tool": "page_add_text", "args": map[string]any{"doc": one, "page": one, "text": "Letter Page", "at": []float64{72, 80}, "size": fontSize}},
		{"tool": "doc_save", "args": map[string]any{"doc": one, "path": "letter.pdf", "full": true}},
		{"tool": "doc_create", "args": map[string]any{"from": "blank", "pages": one, "width": 792, "height": 612}},
		{"tool": "page_add_text", "args": map[string]any{"doc": 2, "page": one, "text": "Landscape Page", "at": []float64{72, 80}, "size": fontSize}},
		{"tool": "doc_save", "args": map[string]any{"doc": 2, "path": "land.pdf", "full": true}},
		{"tool": "doc_combine", "args": map[string]any{"paths": []string{"letter.pdf", "land.pdf"}, "out": "out.pdf"}},
	})
	return mustRead(t, filepath.Join(root, "out.pdf"))
}

func fixtureScanPDF(t *testing.T) []byte {
	t.Helper()
	root := t.TempDir()
	writePNG(t, filepath.Join(root, "scan.png"), 240, 160)
	runFixtureAt(t, root, []map[string]any{
		{"tool": "doc_create", "args": map[string]any{"from": "images", "paths": []string{"scan.png"}, "name": "scan"}},
		{"tool": "doc_save", "args": map[string]any{"doc": one, "path": "out.pdf", "full": true}},
	})
	return mustRead(t, filepath.Join(root, "out.pdf"))
}

func runFixtureScript(t *testing.T, steps []map[string]any) []byte {
	t.Helper()
	root := t.TempDir()
	runFixtureAt(t, root, steps)
	return mustRead(t, filepath.Join(root, "out.pdf"))
}

func runFixtureAt(t *testing.T, root string, steps []map[string]any) *pdfcraftReport {
	t.Helper()
	raw, err := json.Marshal(steps)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "steps.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	bin, err := pdfcraftCLI()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(bin, "run", "--script", filepath.Join(root, "steps.json"), "--root", root, "--report")
	cmd.Dir = root
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("fixture pdfcraft: %v\n%s", err, out)
	}
	var report pdfcraftReport
	if err := json.Unmarshal(out, &report); err != nil || !report.OK {
		t.Fatalf("fixture report: %v %s", err, out)
	}
	return &report
}

func mustRead(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(b, []byte("%PDF")) {
		t.Fatalf("not a PDF at %s", path)
	}
	return b
}

func writePNG(t *testing.T, path string, w, h int) {
	t.Helper()
	var raw []byte
	row := append([]byte{0}, bytes.Repeat([]byte{200, 200, 210}, w)...)
	for i := 0; i < h; i++ {
		raw = append(raw, row...)
	}
	var comp bytes.Buffer
	zw := zlib.NewWriter(&comp)
	if _, err := zw.Write(raw); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	ihdr := make([]byte, 13)
	binary.BigEndian.PutUint32(ihdr[0:4], uint32(w))
	binary.BigEndian.PutUint32(ihdr[4:8], uint32(h))
	ihdr[8] = 8
	ihdr[9] = 2
	var buf bytes.Buffer
	buf.Write([]byte{137, 80, 78, 71, 13, 10, 26, 10})
	writePNGChunk(&buf, []byte("IHDR"), ihdr)
	writePNGChunk(&buf, []byte("IDAT"), comp.Bytes())
	writePNGChunk(&buf, []byte("IEND"), nil)
	if err := os.WriteFile(path, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
}

func writePNGChunk(buf *bytes.Buffer, tag, data []byte) {
	_ = binary.Write(buf, binary.BigEndian, uint32(len(data)))
	buf.Write(tag)
	buf.Write(data)
	crc := crc32.ChecksumIEEE(append(append([]byte{}, tag...), data...))
	_ = binary.Write(buf, binary.BigEndian, crc)
}

func pdfcraftText(t *testing.T, pdf []byte) string {
	t.Helper()
	root := t.TempDir()
	path := filepath.Join(root, "doc.pdf")
	if err := os.WriteFile(path, pdf, 0o600); err != nil {
		t.Fatal(err)
	}
	bin, err := pdfcraftCLI()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(bin, "text", path)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("pdfcraft text: %v\n%s", err, out)
	}
	return string(out)
}

type pageSize struct {
	W, H float64
}

type fontInfo struct {
	Name     string `json:"name"`
	Embedded bool   `json:"embedded"`
}

func pdfcraftPages(t *testing.T, pdf []byte) (int, []pageSize) {
	t.Helper()
	info := pdfcraftInfo(t, pdf)
	sizes := make([]pageSize, 0, len(info.Pages))
	for _, p := range info.Pages {
		sizes = append(sizes, pageSize{W: p.Width, H: p.Height})
	}
	return len(sizes), sizes
}

func pdfcraftFonts(t *testing.T, pdf []byte) []fontInfo {
	t.Helper()
	return pdfcraftInfo(t, pdf).Fonts
}

func pdfcraftInfo(t *testing.T, pdf []byte) (info struct {
	Pages []struct {
		Width  float64 `json:"width"`
		Height float64 `json:"height"`
		Page   int     `json:"page"`
	} `json:"pages"`
	Fonts []fontInfo `json:"fonts"`
}) {
	t.Helper()
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "doc.pdf"), pdf, 0o600); err != nil {
		t.Fatal(err)
	}
	report := runFixtureAt(t, root, []map[string]any{
		{"tool": "doc_open", "args": map[string]any{"path": "doc.pdf"}},
		{"tool": "doc_info", "args": map[string]any{"doc": one}},
	})
	var results []struct {
		Pages []struct {
			Width  float64 `json:"width"`
			Height float64 `json:"height"`
			Page   int     `json:"page"`
		} `json:"pages"`
		Fonts []fontInfo `json:"fonts"`
	}
	if err := json.Unmarshal(report.Steps[one].Result, &results); err != nil {
		t.Fatalf("parse info: %v %s", err, report.Steps[one].Result)
	}
	if len(results) != one {
		t.Fatalf("unexpected info shape")
	}
	info.Pages = results[zero].Pages
	info.Fonts = results[zero].Fonts
	return info
}

func samePageSizes(a, b []pageSize) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].W != b[i].W || a[i].H != b[i].H {
			return false
		}
	}
	return true
}
