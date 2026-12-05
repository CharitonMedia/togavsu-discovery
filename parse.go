package discovery

import (
	"regexp"
	"strings"
)

// Stage 7 section extraction: a section ends at the next heading (or end of input),
// never at a blank line. Ported from Unified's extractDefinitionsAndInstructions.

var (
	defHeading   = regexp.MustCompile(`(?im)(?:^|\n)(?:#{1,3}\s*)?(?:DEFINITIONS?|DEFINED TERMS)[:\s]*\n`)
	insHeading   = regexp.MustCompile(`(?im)(?:^|\n)(?:#{1,3}\s*)?(?:INSTRUCTIONS?|PRELIMINARY INSTRUCTIONS?|GENERAL INSTRUCTIONS?)[:\s]*\n`)
	nextAfterDef = regexp.MustCompile(`(?im)\n(?:#{1,3}\s*)?(?:[IVX]+\.\s+)?(?:INSTRUCTIONS?|INTERROGATOR|REQUEST)`)
	nextAfterIns = regexp.MustCompile(`(?im)\n(?:#{1,3}\s*)?(?:[IVX]+\.\s+)?(?:INTERROGATOR|REQUEST|DEFINITIONS?)`)
	itemRe       = regexp.MustCompile(`(?im)^(?:INTERROGATORY|REQUEST\s+FOR\s+PRODUCTION|REQUEST\s+FOR\s+ADMISSION|REQUEST)\s+(?:NO\.\s*)?([0-9]+[a-z]?)\s*[:.\-]\s*(.*)$`)
	rogWord      = regexp.MustCompile(`(?i)INTERROGATORY`)
	rfpWord      = regexp.MustCompile(`(?i)REQUEST\s+FOR\s+PRODUCTION|REQUESTS?\s+FOR\s+PRODUCTION`)
	rfaWord      = regexp.MustCompile(`(?i)REQUEST\s+FOR\s+ADMISSION|REQUESTS?\s+FOR\s+ADMISSION`)
)

// extractDefinitionsAndInstructions pulls the DEFINITIONS and INSTRUCTIONS sections.
func extractDefinitionsAndInstructions(text string) (definitions, instructions string) {
	src := text + "\n"
	if loc := defHeading.FindStringIndex(src); loc != nil {
		rest := src[loc[one]:]
		end := len(rest)
		if m := nextAfterDef.FindStringIndex(rest); m != nil {
			end = m[0]
		}
		definitions = strings.TrimSpace(src[loc[0] : loc[one]+end])
	}
	if loc := insHeading.FindStringIndex(src); loc != nil {
		rest := src[loc[one]:]
		end := len(rest)
		if m := nextAfterIns.FindStringIndex(rest); m != nil {
			end = m[0]
		}
		instructions = strings.TrimSpace(src[loc[0] : loc[one]+end])
	}
	return definitions, instructions
}

// ParsedItem is one numbered discovery item from a Markdown rendition.
type ParsedItem struct {
	Number    string
	ExactText string
	ItemType  string
	SubParts  []string
}

// splitQuestions splits interrogatories, RFPs and RFAs by numbered headings.
func splitQuestions(text string) []ParsedItem {
	lines := strings.Split(text, "\n")
	var items []ParsedItem
	var cur *ParsedItem
	flush := func() {
		if cur == nil {
			return
		}
		cur.ExactText = strings.TrimSpace(cur.ExactText)
		cur.SubParts = findSubParts(cur.ExactText)
		items = append(items, *cur)
		cur = nil
	}
	for _, line := range lines {
		if m := itemRe.FindStringSubmatch(line); m != nil {
			flush()
			head := m[0]
			num := m[one]
			rest := m[one+one]
			typ := "interrogatory"
			switch {
			case rfaWord.MatchString(head):
				typ = "request_for_admission"
			case rfpWord.MatchString(head):
				typ = "request_for_production"
			case rogWord.MatchString(head):
				typ = "interrogatory"
			default:
				// bare REQUEST NO. N — treat as RFP when the set is production-heavy later
				typ = "request_for_production"
			}
			cur = &ParsedItem{Number: num, ExactText: rest, ItemType: typ}
			continue
		}
		if cur != nil {
			// Stop before signature / certificate blocks.
			trim := strings.TrimSpace(line)
			if strings.EqualFold(trim, "Respectfully submitted,") || strings.EqualFold(trim, "CERTIFICATE OF SERVICE") {
				flush()
				continue
			}
			if cur.ExactText != "" {
				cur.ExactText += "\n" + line
			} else {
				cur.ExactText = line
			}
		}
	}
	flush()
	return items
}

var subPartRe = regexp.MustCompile(`(?m)^\(([a-z])\)\s+`)

func findSubParts(text string) []string {
	var out []string
	for _, m := range subPartRe.FindAllStringSubmatch(text, -1) {
		out = append(out, m[one])
	}
	return out
}

// detectSetType from the split items.
func detectSetType(items []ParsedItem) string {
	var rog, rfp, rfa bool
	for _, it := range items {
		switch it.ItemType {
		case "interrogatory":
			rog = true
		case "request_for_production":
			rfp = true
		case "request_for_admission":
			rfa = true
		}
	}
	n := zero
	if rog {
		n++
	}
	if rfp {
		n++
	}
	if rfa {
		n++
	}
	if n > one {
		return "mixed"
	}
	if rog {
		return "interrogatories"
	}
	if rfp {
		return "requests_for_production"
	}
	if rfa {
		return "requests_for_admission"
	}
	return "unknown"
}
