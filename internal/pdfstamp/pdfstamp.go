// Package pdfstamp stamps exhibit labels and Bates numbers on PDFs in pure Go with
// pdfcpu, so the Discovery image needs no C library and no outside program. The
// original bytes are never changed; every call returns new bytes.
package pdfstamp

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
)

// Range is the inclusive Bates number interval stamped on one file.
type Range struct {
	First int
	Last  int
	Pages int
}

// config is pdfcpu's configuration with no config directory on disk (the module image
// has no writable home) and relaxed validation, so the scanner and word-processor PDFs
// firms actually produce still open.
func config() *model.Configuration {
	conf := model.NewStatelessConfiguration()
	conf.ValidationMode = model.ValidationRelaxed
	return conf
}

// stampDesc places one line of black Helvetica text at the bottom right of each page,
// upright whatever the page rotation, at full size and full opacity.
func stampDesc(points int) string {
	return fmt.Sprintf("fontname:Helvetica, points:%d, position:br, offset:-%d %d, scalefactor:%d abs, rotation:%d, fillcolor:#000000, opacity:%d",
		points, margin, margin, one, zero, one)
}

func watermark(ctx context.Context, text string, points int) (*model.Watermark, error) {
	// pdfcpu reads %p and %P in stamp text as page numbers; keep the text literal.
	text = strings.ReplaceAll(text, "%", "%%")
	return api.TextWatermark(ctx, text, stampDesc(points), true, false, types.POINTS, config())
}

func read(ctx context.Context, pdf []byte) (*model.Context, error) {
	if !bytes.HasPrefix(bytes.TrimLeft(pdf, "\x00\t\n\f\r "), []byte("%PDF")) {
		return nil, errors.New("not a PDF file")
	}
	pctx, err := api.ReadValidateAndOptimize(ctx, bytes.NewReader(pdf), config(), nil)
	if err != nil {
		return nil, fmt.Errorf("could not read the PDF: %w", err)
	}
	return pctx, nil
}

func write(ctx context.Context, pctx *model.Context) ([]byte, error) {
	var out bytes.Buffer
	if err := api.Write(ctx, pctx, &out, config()); err != nil {
		return nil, fmt.Errorf("could not write the stamped PDF: %w", err)
	}
	return out.Bytes(), nil
}

// Label stamps label at the bottom right of every page.
func Label(ctx context.Context, orig []byte, label string, points int) ([]byte, error) {
	label = strings.TrimSpace(label)
	if label == "" {
		return nil, errors.New("exhibit label is required")
	}
	pctx, err := read(ctx, orig)
	if err != nil {
		return nil, err
	}
	wm, err := watermark(ctx, label, points)
	if err != nil {
		return nil, fmt.Errorf("could not set up the stamp: %w", err)
	}
	if err := pdfcpu.AddWatermarks(ctx, pctx, nil, wm); err != nil {
		return nil, fmt.Errorf("could not stamp the PDF: %w", err)
	}
	return write(ctx, pctx)
}

// Number formats prefix plus n zero-padded to digits.
func Number(prefix string, n, digits int) string {
	return fmt.Sprintf("%s%0*d", prefix, digits, n)
}

// Bates stamps files in order with consecutive numbers starting at start, one number
// per page, and returns the stamped files, each file's range and the next unused number.
func Bates(ctx context.Context, files [][]byte, prefix string, start, digits, points int) ([][]byte, []Range, int, error) {
	if len(files) == zero {
		return nil, nil, start, errors.New("no files to Bates-stamp")
	}
	if start < one {
		return nil, nil, start, errors.New("bates start must be at least 1")
	}
	prefix = strings.TrimSpace(prefix)
	if prefix == "" {
		return nil, nil, start, errors.New("bates prefix is required")
	}
	next := start
	stamped := make([][]byte, len(files))
	ranges := make([]Range, len(files))
	for i, raw := range files {
		pctx, err := read(ctx, raw)
		if err != nil {
			return nil, nil, start, fmt.Errorf("file %d: %w", i+one, err)
		}
		pages := pctx.PageCount
		if pages < one {
			return nil, nil, start, fmt.Errorf("file %d: the PDF has no pages", i+one)
		}
		m := make(map[int]*model.Watermark, pages)
		for p := one; p <= pages; p++ {
			wm, err := watermark(ctx, Number(prefix, next+p-one, digits), points)
			if err != nil {
				return nil, nil, start, fmt.Errorf("file %d: could not set up the stamp: %w", i+one, err)
			}
			m[p] = wm
		}
		if err := pdfcpu.AddWatermarksMap(ctx, pctx, m); err != nil {
			return nil, nil, start, fmt.Errorf("file %d: could not stamp the PDF: %w", i+one, err)
		}
		out, err := write(ctx, pctx)
		if err != nil {
			return nil, nil, start, fmt.Errorf("file %d: %w", i+one, err)
		}
		stamped[i] = out
		ranges[i] = Range{First: next, Last: next + pages - one, Pages: pages}
		next += pages
	}
	return stamped, ranges, next, nil
}

// PageCount reads the number of pages.
func PageCount(ctx context.Context, pdf []byte) (int, error) {
	pctx, err := read(ctx, pdf)
	if err != nil {
		return zero, err
	}
	return pctx.PageCount, nil
}

// Size is a page's width and height in points.
type Size struct{ W, H float64 }

// PageSizes reads each page's size in points.
func PageSizes(ctx context.Context, pdf []byte) ([]Size, error) {
	pctx, err := read(ctx, pdf)
	if err != nil {
		return nil, err
	}
	dims, err := pctx.PageDims(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]Size, len(dims))
	for i, d := range dims {
		out[i] = Size{W: d.Width, H: d.Height}
	}
	return out, nil
}

// EmbeddedFonts counts the font programs (FontFile, FontFile2, FontFile3) the PDF
// embeds, wherever they sit, object streams included.
func EmbeddedFonts(ctx context.Context, pdf []byte) (int, error) {
	pctx, err := read(ctx, pdf)
	if err != nil {
		return zero, err
	}
	n := zero
	for _, entry := range pctx.XRefTable.Table {
		if entry == nil || entry.Free || entry.Object == nil {
			continue
		}
		d, ok := entry.Object.(types.Dict)
		if !ok || d.Type() == nil || *d.Type() != "FontDescriptor" {
			continue
		}
		for _, k := range []string{"FontFile", "FontFile2", "FontFile3"} {
			if _, ok := d[k]; ok {
				n++
				break
			}
		}
	}
	return n, nil
}
