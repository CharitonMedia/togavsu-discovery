package acceptance

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"encoding/json"
	"errors"
	"hash/crc32"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func requirePdfcraft(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("pdfcraft-cli"); err != nil {
		if p := os.Getenv("PDFCRAFT_CLI"); p != "" {
			return
		}
		t.Fatalf("pdfcraft-cli required: %v", err)
	}
}

func pdfcraftBin() string {
	if p := os.Getenv("PDFCRAFT_CLI"); p != "" {
		return p
	}
	p, _ := exec.LookPath("pdfcraft-cli")
	return p
}

func minimalPDF() []byte {
	// Valid blank PDF from pdfcraft when available; tiny fallback for non-stamp paths.
	if pdfcraftBin() == "" {
		return []byte("%PDF-1.4\n1 0 obj<<>>endobj\ntrailer<<>>\n%%EOF\n")
	}
	root, err := os.MkdirTemp("", "discovery-minpdf-*")
	if err != nil {
		return []byte("%PDF-1.4\n1 0 obj<<>>endobj\ntrailer<<>>\n%%EOF\n")
	}
	defer os.RemoveAll(root)
	steps := []map[string]any{
		{"tool": "doc_create", "args": map[string]any{"from": "blank", "pages": 1}},
		{"tool": "doc_save", "args": map[string]any{"doc": 1, "path": "out.pdf", "full": true}},
	}
	if err := runPdfcraftAt(root, steps); err != nil {
		return []byte("%PDF-1.4\n1 0 obj<<>>endobj\ntrailer<<>>\n%%EOF\n")
	}
	b, err := os.ReadFile(filepath.Join(root, "out.pdf"))
	if err != nil {
		return []byte("%PDF-1.4\n1 0 obj<<>>endobj\ntrailer<<>>\n%%EOF\n")
	}
	return b
}

func multiPageFlateEmbeddedPDF(t *testing.T) []byte {
	t.Helper()
	requirePdfcraft(t)
	root := t.TempDir()
	if err := runPdfcraftAt(root, []map[string]any{
		{"tool": "doc_create", "args": map[string]any{
			"from": "text",
			"text": "Page One Evidence\nПривет\n\fPage Two Evidence\nМир\n",
			"name": "multi",
		}},
		{"tool": "doc_save", "args": map[string]any{"doc": 1, "path": "out.pdf", "full": true}},
	}); err != nil {
		t.Fatal(err)
	}
	b := mustPDF(t, filepath.Join(root, "out.pdf"))
	if !bytes.Contains(b, []byte("/FlateDecode")) {
		t.Fatal("expected FlateDecode fixture")
	}
	return b
}

func mixedPageSizePDF(t *testing.T) []byte {
	t.Helper()
	requirePdfcraft(t)
	root := t.TempDir()
	if err := runPdfcraftAt(root, []map[string]any{
		{"tool": "doc_create", "args": map[string]any{"from": "blank", "pages": 1, "width": 612, "height": 792}},
		{"tool": "page_add_text", "args": map[string]any{"doc": 1, "page": 1, "text": "Letter Page", "at": []any{72, 80}, "size": 12}},
		{"tool": "doc_save", "args": map[string]any{"doc": 1, "path": "letter.pdf", "full": true}},
		{"tool": "doc_create", "args": map[string]any{"from": "blank", "pages": 1, "width": 792, "height": 612}},
		{"tool": "page_add_text", "args": map[string]any{"doc": 2, "page": 1, "text": "Landscape Page", "at": []any{72, 80}, "size": 12}},
		{"tool": "doc_save", "args": map[string]any{"doc": 2, "path": "land.pdf", "full": true}},
		{"tool": "doc_combine", "args": map[string]any{"paths": []string{"letter.pdf", "land.pdf"}, "out": "out.pdf"}},
	}); err != nil {
		t.Fatal(err)
	}
	return mustPDF(t, filepath.Join(root, "out.pdf"))
}

func scanImagePDF(t *testing.T) []byte {
	t.Helper()
	requirePdfcraft(t)
	root := t.TempDir()
	writePNG(t, filepath.Join(root, "scan.png"), 240, 160)
	if err := runPdfcraftAt(root, []map[string]any{
		{"tool": "doc_create", "args": map[string]any{"from": "images", "paths": []string{"scan.png"}, "name": "scan"}},
		{"tool": "doc_save", "args": map[string]any{"doc": 1, "path": "out.pdf", "full": true}},
	}); err != nil {
		t.Fatal(err)
	}
	return mustPDF(t, filepath.Join(root, "out.pdf"))
}

func runPdfcraftAt(root string, steps []map[string]any) error {
	raw, err := json.Marshal(steps)
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(root, "steps.json"), raw, 0o600); err != nil {
		return err
	}
	cmd := exec.Command(pdfcraftBin(), "run", "--script", filepath.Join(root, "steps.json"), "--root", root, "--report")
	cmd.Dir = root
	out, err := cmd.CombinedOutput()
	if err != nil {
		return err
	}
	var report struct {
		OK bool `json:"ok"`
	}
	if err := json.Unmarshal(out, &report); err != nil {
		return err
	}
	if !report.OK {
		return errors.New("pdfcraft-cli reported failure")
	}
	return nil
}

func mustPDF(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(b, []byte("%PDF")) {
		t.Fatalf("not a PDF: %s", path)
	}
	return b
}

func pdfcraftTextBytes(t *testing.T, pdf []byte) string {
	t.Helper()
	root := t.TempDir()
	path := filepath.Join(root, "doc.pdf")
	if err := os.WriteFile(path, pdf, 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(pdfcraftBin(), "text", path)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("pdfcraft text: %v\n%s", err, out)
	}
	return string(out)
}

func pdfcraftPageCount(t *testing.T, pdf []byte) int {
	t.Helper()
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "doc.pdf"), pdf, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := runPdfcraftAt(root, []map[string]any{
		{"tool": "doc_open", "args": map[string]any{"path": "doc.pdf"}},
		{"tool": "doc_info", "args": map[string]any{"doc": 1}},
	}); err != nil {
		t.Fatal(err)
	}
	// Re-run with report capture.
	raw, _ := json.Marshal([]map[string]any{
		{"tool": "doc_open", "args": map[string]any{"path": "doc.pdf"}},
		{"tool": "doc_info", "args": map[string]any{"doc": 1}},
	})
	_ = os.WriteFile(filepath.Join(root, "steps.json"), raw, 0o600)
	cmd := exec.Command(pdfcraftBin(), "run", "--script", filepath.Join(root, "steps.json"), "--root", root, "--report")
	cmd.Dir = root
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatal(err)
	}
	var report struct {
		Steps []struct {
			Result json.RawMessage `json:"result"`
		} `json:"steps"`
	}
	if err := json.Unmarshal(out, &report); err != nil {
		t.Fatal(err)
	}
	var results []struct {
		Pages []any `json:"pages"`
	}
	if err := json.Unmarshal(report.Steps[1].Result, &results); err != nil {
		t.Fatal(err)
	}
	return len(results[0].Pages)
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
	_ = zw.Close()
	ihdr := make([]byte, 13)
	binary.BigEndian.PutUint32(ihdr[0:4], uint32(w))
	binary.BigEndian.PutUint32(ihdr[4:8], uint32(h))
	ihdr[8], ihdr[9] = 8, 2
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
