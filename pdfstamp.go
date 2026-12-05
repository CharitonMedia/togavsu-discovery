package discovery

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// BatesRange is the inclusive Bates number interval for one produced file.
type BatesRange struct {
	First int
	Last  int
	Pages int
}

type pdfcraftReport struct {
	OK    bool `json:"ok"`
	Steps []struct {
		Status string          `json:"status"`
		Tool   string          `json:"tool"`
		Error  json.RawMessage `json:"error"`
		Result json.RawMessage `json:"result"`
	} `json:"steps"`
}

type batesMultiResult struct {
	Completed int `json:"completed"`
	Failed    int `json:"failed"`
	Files     []struct {
		Status string `json:"status"`
		Input  string `json:"input"`
		Output string `json:"output"`
		First  int    `json:"first"`
		Last   int    `json:"last"`
		Pages  int    `json:"pages"`
		Error  string `json:"error"`
	} `json:"files"`
}

func pdfcraftCLI() (string, error) {
	p, err := exec.LookPath("pdfcraft-cli")
	if err != nil {
		return "", fmt.Errorf("pdfcraft-cli not found on PATH (install the pinned 0.21.1 release): %w", err)
	}
	return p, nil
}

// runPdfcraftScript runs pdfcraft-cli with --root confined to root and --report.
// There is no time limit. On any step failure it returns a clear error.
func runPdfcraftScript(root string, steps []map[string]any) (*pdfcraftReport, error) {
	bin, err := pdfcraftCLI()
	if err != nil {
		return nil, err
	}
	scriptPath := filepath.Join(root, "steps.json")
	raw, err := json.Marshal(steps)
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(scriptPath, raw, os.FileMode(fileModeOwnerRW)); err != nil {
		return nil, err
	}
	cmd := exec.Command(bin, "run", "--script", scriptPath, "--root", root, "--report")
	cmd.Dir = root
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = strings.TrimSpace(stdout.String())
		}
		if msg == "" {
			msg = err.Error()
		}
		return nil, fmt.Errorf("pdfcraft-cli failed: %s", msg)
	}
	var report pdfcraftReport
	if err := json.Unmarshal(stdout.Bytes(), &report); err != nil {
		return nil, fmt.Errorf("pdfcraft-cli report: %w", err)
	}
	if !report.OK {
		return nil, fmt.Errorf("pdfcraft-cli reported failure: %s", strings.TrimSpace(stdout.String()))
	}
	for _, step := range report.Steps {
		if step.Status != "ok" {
			detail := strings.TrimSpace(string(step.Error))
			if detail == "" {
				detail = strings.TrimSpace(string(step.Result))
			}
			if detail == "" {
				detail = step.Status
			}
			return nil, fmt.Errorf("pdfcraft-cli %s: %s", step.Tool, detail)
		}
	}
	return &report, nil
}

func withPdfcraftJob(fn func(root string) error) error {
	root, err := os.MkdirTemp("", "discovery-pdfcraft-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(root)
	return fn(root)
}

// stampPDF builds a derivative PDF with label on every page via pdfcraft-cli
// (doc_open → doc_header_footer → doc_save). The original bytes are never mutated.
func stampPDF(orig []byte, label string) ([]byte, error) {
	label = strings.TrimSpace(label)
	if label == "" {
		return nil, fmt.Errorf("exhibit label is required")
	}
	var out []byte
	err := withPdfcraftJob(func(root string) error {
		inPath := filepath.Join(root, "original.pdf")
		if err := os.WriteFile(inPath, orig, os.FileMode(fileModeOwnerRW)); err != nil {
			return err
		}
		steps := []map[string]any{
			{"tool": "doc_open", "args": map[string]any{"path": "original.pdf"}},
			{"tool": "doc_header_footer", "args": map[string]any{
				"doc":          one,
				"footer_right": label,
				"font":         "Helvetica",
				"font_size":    float64(exhibitStampFontSize),
			}},
			{"tool": "doc_save", "args": map[string]any{
				"doc":  one,
				"path": "stamped.pdf",
				"full": true,
			}},
		}
		if _, err := runPdfcraftScript(root, steps); err != nil {
			return err
		}
		b, err := readInsideJobRoot(root, "stamped.pdf")
		if err != nil {
			return fmt.Errorf("pdfcraft-cli stamp output missing: %w", err)
		}
		out = b
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// stampPDFBatesMulti Bates-stamps files in production order with one doc_bates_multi
// run. Returns stamped PDF bytes, inclusive ranges per file, and the next unused number.
func stampPDFBatesMulti(files [][]byte, prefix string, start int) ([][]byte, []BatesRange, int, error) {
	if len(files) == 0 {
		return nil, nil, start, fmt.Errorf("no files to Bates-stamp")
	}
	if start < one {
		return nil, nil, start, fmt.Errorf("bates start must be at least 1")
	}
	prefix = strings.TrimSpace(prefix)
	if prefix == "" {
		return nil, nil, start, fmt.Errorf("bates prefix is required")
	}
	var stamped [][]byte
	var ranges []BatesRange
	var next int
	err := withPdfcraftJob(func(root string) error {
		inDir := filepath.Join(root, "in")
		outDir := filepath.Join(root, "out")
		if err := os.MkdirAll(inDir, os.FileMode(dirModeOwnerRWX)); err != nil {
			return err
		}
		if err := os.MkdirAll(outDir, os.FileMode(dirModeOwnerRWX)); err != nil {
			return err
		}
		fileArgs := make([]map[string]any, 0, len(files))
		for i, raw := range files {
			name := fmt.Sprintf("file-%0*d.pdf", batesDigits, i+one)
			if err := os.WriteFile(filepath.Join(inDir, name), raw, os.FileMode(fileModeOwnerRW)); err != nil {
				return err
			}
			fileArgs = append(fileArgs, map[string]any{
				"input":  filepath.Join("in", name),
				"output": filepath.Join("out", name),
			})
		}
		steps := []map[string]any{{
			"tool": "doc_bates_multi",
			"args": map[string]any{
				"prefix":       prefix,
				"start_number": start,
				"digits":       batesDigits,
				"files":        fileArgs,
			},
		}}
		report, err := runPdfcraftScript(root, steps)
		if err != nil {
			return err
		}
		if len(report.Steps) != one {
			return fmt.Errorf("pdfcraft-cli bates: unexpected step count %d", len(report.Steps))
		}
		var results []batesMultiResult
		if err := json.Unmarshal(report.Steps[zero].Result, &results); err != nil {
			return fmt.Errorf("pdfcraft-cli bates report: %w", err)
		}
		if len(results) != one {
			return fmt.Errorf("pdfcraft-cli bates: unexpected result shape")
		}
		res := results[zero]
		if res.Failed != zero || res.Completed != len(files) || len(res.Files) != len(files) {
			return fmt.Errorf("pdfcraft-cli bates incomplete: completed=%d failed=%d files=%d", res.Completed, res.Failed, len(res.Files))
		}
		stamped = make([][]byte, len(files))
		ranges = make([]BatesRange, len(files))
		maxLast := start - one
		for i, f := range res.Files {
			if f.Status != "ok" {
				detail := f.Error
				if detail == "" {
					detail = f.Status
				}
				return fmt.Errorf("pdfcraft-cli bates file %d: %s", i+one, detail)
			}
			b, err := readInsideJobRoot(root, f.Output)
			if err != nil {
				return fmt.Errorf("pdfcraft-cli bates output missing for file %d: %w", i+one, err)
			}
			stamped[i] = b
			ranges[i] = BatesRange{First: f.First, Last: f.Last, Pages: f.Pages}
			if f.Last > maxLast {
				maxLast = f.Last
			}
		}
		next = maxLast + one
		return nil
	})
	if err != nil {
		return nil, nil, start, err
	}
	return stamped, ranges, next, nil
}

// readInsideJobRoot reads path only when it resolves inside root. Absolute report
// paths are accepted only when they stay under the job root; anything else is refused.
func readInsideJobRoot(root, path string) ([]byte, error) {
	root = filepath.Clean(root)
	candidate := path
	if !filepath.IsAbs(candidate) {
		candidate = filepath.Join(root, candidate)
	}
	candidate = filepath.Clean(candidate)
	rel, err := filepath.Rel(root, candidate)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return nil, fmt.Errorf("pdfcraft output path outside job root: %s", path)
	}
	return os.ReadFile(candidate)
}

// formatBatesNumber renders prefix + zero-padded number with batesDigits width.
func formatBatesNumber(prefix string, n int) string {
	return fmt.Sprintf("%s%0*d", prefix, batesDigits, n)
}

func stampFailed(msg string) error {
	return &inputError{Status: http.StatusUnprocessableEntity, Code: "pdfcraft_failed", Msg: msg}
}
