package pdfstamp

import (
	"context"
	"encoding/hex"
	"fmt"
	"strings"

	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
)

// Text returns the text that each page's content streams and the form XObjects they
// draw show, one line per text-showing operator, pages separated by form feeds. Bytes
// are read as Latin-1, which covers the standard fonts stamps and simple documents use;
// it is a check of what a page shows, not a layout-aware extractor.
func Text(ctx context.Context, pdf []byte) (string, error) {
	pctx, err := read(ctx, pdf)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	for p := one; p <= pctx.PageCount; p++ {
		d, _, _, err := pctx.PageDict(ctx, p, true)
		if err != nil {
			return "", fmt.Errorf("page %d: %w", p, err)
		}
		content, err := pctx.PageContent(d, p)
		if err != nil && err != model.ErrNoContent {
			return "", fmt.Errorf("page %d: %w", p, err)
		}
		drawn := showText(&b, content)
		if err := formText(pctx.XRefTable, d, drawn, &b, map[int]bool{}); err != nil {
			return "", fmt.Errorf("page %d: %w", p, err)
		}
		b.WriteString("\f")
	}
	return b.String(), nil
}

// formText adds the text of the form XObjects in d's resources that the content drew
// with Do, following nested forms once each. A form that sits in the resources but is
// never drawn shows nothing and adds no text.
func formText(xt *model.XRefTable, d types.Dict, drawn []string, b *strings.Builder, seen map[int]bool) error {
	res, err := xt.DereferenceDict(d["Resources"])
	if err != nil || res == nil {
		return err
	}
	xobjs, err := xt.DereferenceDict(res["XObject"])
	if err != nil || xobjs == nil {
		return err
	}
	for _, name := range drawn {
		o, ok := xobjs[name]
		if !ok {
			continue
		}
		if ref, ok := o.(types.IndirectRef); ok {
			if seen[ref.ObjectNumber.Value()] {
				continue
			}
			seen[ref.ObjectNumber.Value()] = true
		}
		sd, _, err := xt.DereferenceStreamDict(o)
		if err != nil || sd == nil {
			continue
		}
		if st := sd.Dict.Subtype(); st == nil || *st != "Form" {
			continue
		}
		if err := sd.Decode(); err != nil {
			return err
		}
		inner := showText(b, sd.Content)
		if err := formText(xt, sd.Dict, inner, b, seen); err != nil {
			return err
		}
	}
	return nil
}

// showText writes the string operands of Tj, TJ, ' and " in a content stream and returns
// the names of the XObjects it draws with Do, in order.
func showText(b *strings.Builder, content []byte) []string {
	var last, name string
	var drawn []string
	var array []string
	inArray := false
	for i := zero; i < len(content); {
		c := content[i]
		switch {
		case c == '%':
			for i < len(content) && content[i] != '\n' && content[i] != '\r' {
				i++
			}
		case c == '(':
			s, n := literal(content[i:])
			i += n
			if inArray {
				array = append(array, s)
			} else {
				last = s
			}
		case c == '<' && i+one < len(content) && content[i+one] == '<':
			i += one + one
		case c == '<':
			end := strings.IndexByte(string(content[i:]), '>')
			if end < zero {
				return drawn
			}
			s := hexString(content[i+one : i+end])
			i += end + one
			if inArray {
				array = append(array, s)
			} else {
				last = s
			}
		case c == '[':
			inArray, array = true, nil
			i++
		case c == ']':
			inArray = false
			last = strings.Join(array, "")
			i++
		case c == '/':
			start := i + one
			i++
			for i < len(content) && isRegular(content[i]) {
				i++
			}
			name = decodeName(content[start:i])
		case isRegular(c):
			start := i
			for i < len(content) && isRegular(content[i]) {
				i++
			}
			switch string(content[start:i]) {
			case "Do":
				drawn = append(drawn, name)
			case "Tj", "TJ", "'", `"`:
				b.WriteString(last)
				b.WriteString("\n")
				last = ""
			}
		default:
			i++
		}
	}
	return drawn
}

func isRegular(c byte) bool {
	return !strings.ContainsRune(" \t\r\n\f\x00()<>[]{}/%", rune(c))
}

func latin1(raw []byte) string {
	r := make([]rune, len(raw))
	for i, c := range raw {
		r[i] = rune(c)
	}
	return string(r)
}

func hexString(raw []byte) string {
	s := strings.Map(func(r rune) rune {
		if strings.ContainsRune(" \t\r\n\f", r) {
			return rune(-one)
		}
		return r
	}, string(raw))
	if len(s)%(one+one) == one {
		s += "0"
	}
	out, err := hex.DecodeString(s)
	if err != nil {
		return ""
	}
	return latin1(out)
}

// literal reads a PDF literal string starting at '(' and returns it with the bytes used.
func literal(in []byte) (string, int) {
	var out []byte
	depth := zero
	for i := zero; i < len(in); i++ {
		c := in[i]
		switch {
		case c == '(':
			if depth > zero {
				out = append(out, c)
			}
			depth++
		case c == ')':
			depth--
			if depth == zero {
				return latin1(out), i + one
			}
			out = append(out, c)
		case c == '\\' && i+one < len(in):
			i++
			e := in[i]
			switch e {
			case 'n':
				out = append(out, '\n')
			case 'r':
				out = append(out, '\r')
			case 't':
				out = append(out, '\t')
			case 'b':
				out = append(out, '\b')
			case 'f':
				out = append(out, '\f')
			case '\r', '\n':
				if e == '\r' && i+one < len(in) && in[i+one] == '\n' {
					i++
				}
			default:
				if e >= '0' && e <= '7' {
					v := int(e - '0')
					for k := one; k < octalDigits && i+one < len(in) && in[i+one] >= '0' && in[i+one] <= '7'; k++ {
						i++
						v = v*octalBase + int(in[i]-'0')
					}
					out = append(out, byte(v))
				} else {
					out = append(out, e)
				}
			}
		default:
			out = append(out, c)
		}
	}
	return latin1(out), len(in)
}

// decodeName reads a PDF name's #xx escapes.
func decodeName(raw []byte) string {
	var out []byte
	for i := zero; i < len(raw); i++ {
		if raw[i] == '#' && i+one+one < len(raw) {
			if v, err := hex.DecodeString(string(raw[i+one : i+one+one+one])); err == nil {
				out = append(out, v[zero])
				i += one + one
				continue
			}
		}
		out = append(out, raw[i])
	}
	return string(out)
}
