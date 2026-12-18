// Package pdffixture writes small synthetic PDFs for tests: pages of a given size with
// Helvetica text lines in FlateDecode content streams, or a gray image page like a scan.
// No test needs an outside program to make a PDF.
package pdffixture

import (
	"bytes"
	"compress/zlib"
	"fmt"
	"strings"

	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/goregular"
	"golang.org/x/image/font/sfnt"
	"golang.org/x/image/math/fixed"
)

// Page is one page: its size in points and either text lines or a scan-like image.
// Embedded draws the lines in an embedded TrueType font (Go Regular) instead of the
// standard Helvetica, the way word processors save documents.
type Page struct {
	W, H     float64
	Lines    []string
	Scan     bool
	Embedded bool
	// Undrawn puts a form XObject holding this text in the page's resources without
	// drawing it, to check that readers report only what a page shows.
	Undrawn string
}

// Embedded is a US Letter page of text lines drawn in an embedded TrueType font.
func Embedded(lines ...string) Page {
	return Page{W: letterW, H: letterH, Lines: lines, Embedded: true}
}

// Letter is a US Letter page of text lines.
func Letter(lines ...string) Page {
	return Page{W: letterW, H: letterH, Lines: lines}
}

// Landscape is a US Letter page turned sideways.
func Landscape(lines ...string) Page {
	return Page{W: letterH, H: letterW, Lines: lines}
}

// Scan is a US Letter page holding one gray image and no text.
func Scan() Page {
	return Page{W: letterW, H: letterH, Scan: true}
}

// Build writes a PDF with the pages in order.
func Build(pages ...Page) []byte {
	var objs []string
	add := func(s string) int {
		objs = append(objs, s)
		return len(objs)
	}
	catalog := add("") // filled in below
	pagesObj := add("")
	font := add("<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>")
	embedded := zero
	for _, p := range pages {
		if p.Embedded && embedded == zero {
			ttf := deflate(goregular.TTF)
			file := add(fmt.Sprintf("<< /Length %d /Length1 %d /Filter /FlateDecode >>\nstream\n%s\nendstream", len(ttf), len(goregular.TTF), ttf))
			desc := add(fmt.Sprintf("<< /Type /FontDescriptor /FontName /GoRegular /Flags %d /FontBBox [-%d -%d %d %d] /ItalicAngle 0 /Ascent %d /Descent -%d /CapHeight %d /StemV %d /FontFile2 %d 0 R >>",
				nonsymbolic, bboxPad, bboxPad, bboxSize, bboxSize, ascent, descent, ascent, stemV, file))
			embedded = add(fmt.Sprintf("<< /Type /Font /Subtype /TrueType /BaseFont /GoRegular /FirstChar %d /LastChar %d /Widths [%s] /Encoding /WinAnsiEncoding /FontDescriptor %d 0 R >>",
				firstChar, lastChar, widths(), desc))
		}
	}
	var kids []string
	for _, p := range pages {
		var content bytes.Buffer
		res := fmt.Sprintf("<< /Font << /F1 %d 0 R >> >>", font)
		face := "F1"
		if p.Embedded {
			res = fmt.Sprintf("<< /Font << /F2 %d 0 R >> >>", embedded)
			face = "F2"
		}
		if p.Scan {
			img := deflate(bytes.Repeat([]byte{grayLevel}, scanW*scanH))
			im := add(fmt.Sprintf("<< /Type /XObject /Subtype /Image /Width %d /Height %d /ColorSpace /DeviceGray /BitsPerComponent %d /Filter /FlateDecode /Length %d >>\nstream\n%s\nendstream",
				scanW, scanH, bitsPerComponent, len(img), img))
			res = fmt.Sprintf("<< /XObject << /Im1 %d 0 R >> >>", im)
			fmt.Fprintf(&content, "q %g 0 0 %g 0 0 cm /Im1 Do Q\n", p.W, p.H)
		}
		if p.Undrawn != "" {
			form := fmt.Sprintf("BT /F1 %d Tf %d %d Td (%s) Tj ET", fontSize, inch, inch, escape(p.Undrawn))
			fx := add(fmt.Sprintf("<< /Type /XObject /Subtype /Form /BBox [0 0 %g %g] /Resources << /Font << /F1 %d 0 R >> >> /Length %d >>\nstream\n%s\nendstream", p.W, p.H, font, len(form), form))
			res = strings.TrimSuffix(res, " >>") + fmt.Sprintf(" /XObject << /Fx1 %d 0 R >> >>", fx)
		}
		for i, line := range p.Lines {
			fmt.Fprintf(&content, "BT /%s %d Tf %d %g Td (%s) Tj ET\n", face, fontSize, inch, p.H-float64(inch)-float64(i*lineGap), escape(line))
		}
		z := deflate(content.Bytes())
		c := add(fmt.Sprintf("<< /Length %d /Filter /FlateDecode >>\nstream\n%s\nendstream", len(z), z))
		pg := add(fmt.Sprintf("<< /Type /Page /Parent %d 0 R /MediaBox [0 0 %g %g] /Resources %s /Contents %d 0 R >>", pagesObj, p.W, p.H, res, c))
		kids = append(kids, fmt.Sprintf("%d 0 R", pg))
	}
	objs[catalog-1] = fmt.Sprintf("<< /Type /Catalog /Pages %d 0 R >>", pagesObj)
	objs[pagesObj-1] = fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", strings.Join(kids, " "), len(kids))

	var out bytes.Buffer
	out.WriteString("%PDF-1.7\n%\xe2\xe3\xcf\xd3\n")
	offsets := make([]int, len(objs))
	for i, o := range objs {
		offsets[i] = out.Len()
		fmt.Fprintf(&out, "%d 0 obj\n%s\nendobj\n", i+1, o)
	}
	xref := out.Len()
	fmt.Fprintf(&out, "xref\n0 %d\n0000000000 65535 f \n", len(objs)+1)
	for _, off := range offsets {
		fmt.Fprintf(&out, "%010d 00000 n \n", off)
	}
	fmt.Fprintf(&out, "trailer\n<< /Size %d /Root %d 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objs)+1, catalog, xref)
	return out.Bytes()
}

func escape(s string) string {
	r := strings.NewReplacer(`\`, `\\`, "(", `\(`, ")", `\)`)
	return r.Replace(s)
}

func deflate(raw []byte) []byte {
	var b bytes.Buffer
	w := zlib.NewWriter(&b)
	_, _ = w.Write(raw)
	_ = w.Close()
	return b.Bytes()
}

// widths lists Go Regular's advance widths for the printable ASCII codes, in the
// thousandths of an em PDF uses.
func widths() string {
	f, err := sfnt.Parse(goregular.TTF)
	if err != nil {
		panic(err)
	}
	var buf sfnt.Buffer
	upem := fixed.Int26_6(f.UnitsPerEm())
	var out []string
	for c := firstChar; c <= lastChar; c++ {
		gi, err := f.GlyphIndex(&buf, rune(c))
		if err != nil {
			panic(err)
		}
		adv, err := f.GlyphAdvance(&buf, gi, upem, font.HintingNone)
		if err != nil {
			panic(err)
		}
		out = append(out, fmt.Sprint(int(adv)*thousand/int(upem)))
	}
	return strings.Join(out, " ")
}
