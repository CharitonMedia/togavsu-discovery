package discovery

import (
	"context"
	"net/http"

	"github.com/CharitonMedia/togavsu-discovery/internal/pdfstamp"
)

// Exhibit stamps and Bates numbers are drawn in pure Go (internal/pdfstamp, on pdfcpu)
// inside this binary. No outside program runs and the image carries no C library.

// BatesRange is the inclusive Bates number interval for one produced file.
type BatesRange = pdfstamp.Range

// stampPDF builds a derivative PDF with label at the bottom right of every page. The
// original bytes are never mutated.
func stampPDF(ctx context.Context, orig []byte, label string) ([]byte, error) {
	return pdfstamp.Label(ctx, orig, label, exhibitStampFontSize)
}

// stampPDFBatesMulti Bates-stamps files in production order. Returns stamped PDF bytes,
// inclusive ranges per file, and the next unused number.
func stampPDFBatesMulti(ctx context.Context, files [][]byte, prefix string, start int) ([][]byte, []BatesRange, int, error) {
	return pdfstamp.Bates(ctx, files, prefix, start, batesDigits, exhibitStampFontSize)
}

// formatBatesNumber renders prefix + zero-padded number with batesDigits width.
func formatBatesNumber(prefix string, n int) string {
	return pdfstamp.Number(prefix, n, batesDigits)
}

func stampFailed(msg string) error {
	return &inputError{Status: http.StatusUnprocessableEntity, Code: "stamp_failed", Msg: msg}
}
