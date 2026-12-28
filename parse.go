package discovery

import (
	"regexp"
	"strconv"
	"strings"
)

// Stage 7 section extraction: a section ends at the next heading (or end of input),
// never at a blank line. Ported from Unified's extractDefinitionsAndInstructions.

var (
	defHeading   = regexp.MustCompile(`(?im)(?:^|\n)(?:#{1,3}\s*)?(?:DEFINITIONS?|DEFINED TERMS)[:\s]*\n`)
	insHeading   = regexp.MustCompile(`(?im)(?:^|\n)(?:#{1,3}\s*)?(?:INSTRUCTIONS?|PRELIMINARY INSTRUCTIONS?|GENERAL INSTRUCTIONS?)[:\s]*\n`)
	nextAfterDef = regexp.MustCompile(`(?im)\n(?:#{1,3}\s*)?(?:[IVX]+\.\s+)?(?:INSTRUCTIONS?|INTERROGATOR|REQUEST)`)
	nextAfterIns = regexp.MustCompile(`(?im)\n(?:#{1,3}\s*)?(?:[IVX]+\.\s+)?(?:INTERROGATOR|REQUEST|DEFINITIONS?)`)
	itemRe       = regexp.MustCompile(`(?im)^(?:INTERROGATORY|REQUEST\s+FOR\s+PRODUCTION|REQUEST\s+FOR\s+ADMISSION|REQUEST)\s+(?:NO\.\s*)?([0-9]+[a-z]?)(?:\s*[:.\-]\s*(.*)|\s*)$`)
	rogWord      = regexp.MustCompile(`(?i)INTERROGATORY`)
	rfpWord      = regexp.MustCompile(`(?i)REQUEST\s+FOR\s+PRODUCTION|REQUESTS?\s+FOR\s+PRODUCTION`)
	rfaWord      = regexp.MustCompile(`(?i)REQUEST\s+FOR\s+ADMISSION|REQUESTS?\s+FOR\s+ADMISSION`)
	// altItemRe is a labelled request heading itemRe misses, such as "INTERROGATORY
	// NUMBER 7:". A line it matches that the split did not take marks the split partial.
	altItemRe = regexp.MustCompile(`(?i)^\s*(?:INTERROGATORY|REQUEST\s+FOR\s+PRODUCTION|REQUEST\s+FOR\s+ADMISSION|REQUEST)\s+(?:NUMBER|NO\.?)\s*([0-9]+[a-z]?)\s*[:.\-]\s*(.*)$`)
	// bareItemRe is a bare numbered request line ("1." or "1)") in a document with no
	// labelled items. It runs on a trimmed line.
	bareItemRe = regexp.MustCompile(`^([0-9]{1,3}[a-z]?)\s*[.)]\s*(.*)$`)
	// blockHeadingRe is a standalone DEFINITIONS or INSTRUCTIONS heading line: the
	// numbered lines under one are the block's own list, not requests.
	blockHeadingRe = regexp.MustCompile(`(?i)^(?:#{1,3}\s*)?(?:PRELIMINARY INSTRUCTIONS?|GENERAL INSTRUCTIONS?|INSTRUCTIONS?|DEFINITIONS?|DEFINED TERMS)\s*:?\s*$`)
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

// parseQuality is what the split's own read of a document says about itself.
type parseQuality struct {
	// Flag is "" when the split read the document completely, "empty" when it read no
	// requests at all, and "partial" when numbered request lines went untaken.
	Flag string
	// Missed are the numbers of the requests a partial split left untaken.
	Missed []string
}

// splitQuestions splits interrogatories, RFPs and RFAs by numbered headings.
func splitQuestions(text string) []ParsedItem {
	items, _ := splitQuestionsWithQuality(text)
	return items
}

// splitQuestionsWithQuality splits the document and reads the split's quality with it:
// labelled items (INTERROGATORY / REQUEST keywords) win; bare "N." / "N)" lines count as
// requests only when the document has no labelled items; and an untaken labelled heading
// ("INTERROGATORY NUMBER 7:") or an interior numbering gap marks the split partial with
// the numbers left untaken. A document with no requests at all reads empty.
func splitQuestionsWithQuality(text string) ([]ParsedItem, parseQuality) {
	items, takenLines := splitLabelled(text)
	if len(items) > zero {
		missed := mergeMissed(untakenLabels(text, takenLines), sequenceGaps(items))
		if len(missed) > zero {
			return items, parseQuality{Flag: "partial", Missed: missed}
		}
		return items, parseQuality{}
	}
	if bare := splitBare(text); len(bare) > zero {
		if missed := sequenceGaps(bare); len(missed) > zero {
			return bare, parseQuality{Flag: "partial", Missed: missed}
		}
		return bare, parseQuality{}
	}
	return nil, parseQuality{Flag: "empty"}
}

// mergeMissed combines missed numbers in order without duplicates.
func mergeMissed(groups ...[]string) []string {
	var out []string
	seen := map[string]bool{}
	for _, g := range groups {
		for _, num := range g {
			if !seen[num] {
				seen[num] = true
				out = append(out, num)
			}
		}
	}
	return out
}

// sequenceGaps finds interior integer gaps within each item type's numbering (for
// example 1 followed by 3 reports "2"). Starting above 1 (e.g. a second set starting at
// 11) is not treated as a gap, and large jumps (> 25) are ignored so stray numbers don't
// flood the list.
func sequenceGaps(items []ParsedItem) []string {
	lastByType := map[string]int{}
	var out []string
	for _, it := range items {
		n, err := strconv.Atoi(splitBase(it.Number))
		if err != nil || n <= zero {
			continue
		}
		prev, ok := lastByType[it.ItemType]
		if ok && n > prev+one && n-prev <= maxSequenceGap {
			for k := prev + one; k < n; k++ {
				out = append(out, strconv.Itoa(k))
			}
		}
		if !ok || n > prev {
			lastByType[it.ItemType] = n
		}
	}
	return out
}

// stopsAtSignature reports whether a line ends the requests: the signature or the
// certificate of service follows, and nothing after them is a request.
func stopsAtSignature(trim string) bool {
	return strings.EqualFold(trim, "Respectfully submitted,") || strings.EqualFold(trim, "CERTIFICATE OF SERVICE")
}

// untakenLabels finds labelled request headings the split did not take, in document
// order and without repeats. Only labelled shapes count here: in a document with
// labelled items, a bare "3." line is instruction or list text, not a missed request.
func untakenLabels(text string, takenLines map[int]bool) []string {
	var out []string
	seen := map[string]bool{}
	for i, line := range strings.Split(text, "\n") {
		trim := strings.TrimSpace(line)
		if trim == "" {
			continue
		}
		if stopsAtSignature(trim) {
			break
		}
		if takenLines[i] {
			continue
		}
		m := altItemRe.FindStringSubmatch(trim)
		if m == nil {
			continue
		}
		if num := m[one]; !seen[num] {
			seen[num] = true
			out = append(out, num)
		}
	}
	return out
}

// splitBare reads bare numbered request lines ("1." / "1)") from a document with no
// labelled items. Numbered lines inside a DEFINITIONS or INSTRUCTIONS block and
// anything after the signature or certificate of service are not requests: a block's
// own numbered list runs on in sequence, and the first line out of sequence (or a
// question while the block has shown no list yet) starts the requests.
func splitBare(text string) []ParsedItem {
	typ := bareItemType(text)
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
	inBlock, blockNext := false, one
	blockSeen := zero
	for _, line := range strings.Split(text, "\n") {
		trim := strings.TrimSpace(line)
		if trim == "" {
			continue
		}
		if stopsAtSignature(trim) {
			break
		}
		if blockHeadingRe.MatchString(trim) {
			flush()
			inBlock, blockSeen, blockNext = true, zero, one
			continue
		}
		m := bareItemRe.FindStringSubmatch(trim)
		if m != nil {
			num, rest := m[one], m[one+one]
			if inBlock && bareContinuesBlock(num, rest, &blockSeen, &blockNext) {
				continue
			}
			inBlock = false
			flush()
			cur = &ParsedItem{Number: num, ExactText: rest, ItemType: typ}
			continue
		}
		if cur != nil {
			cur.ExactText += "\n" + line
		}
	}
	flush()
	return items
}

// bareContinuesBlock reports whether a bare numbered line is still the block's own
// numbered list: the list runs on in sequence once it has shown one line, and a line
// that asks a question starts the requests before the block has shown any.
func bareContinuesBlock(num, rest string, blockSeen, blockNext *int) bool {
	n, err := strconv.Atoi(splitBase(num))
	if err != nil {
		return false
	}
	if *blockSeen > zero {
		if n != *blockNext {
			return false
		}
		*blockSeen++
		*blockNext++
		return true
	}
	if n != one || strings.Contains(rest, "?") {
		return false
	}
	*blockSeen++
	*blockNext++
	return true
}

// bareItemType is the item type a bare numbered document's requests carry: the kind the
// document's own words name first, and an interrogatory when nothing names a kind.
func bareItemType(text string) string {
	best, bestAt, found := "", zero, false
	for _, h := range []struct {
		re  *regexp.Regexp
		typ string
	}{{rfaWord, "request_for_admission"}, {rfpWord, "request_for_production"}, {rogWord, "interrogatory"}} {
		if loc := h.re.FindStringIndex(text); loc != nil && (!found || loc[zero] < bestAt) {
			best, bestAt, found = h.typ, loc[zero], true
		}
	}
	if !found {
		return "interrogatory"
	}
	return best
}

// splitLabelled splits interrogatories, RFPs and RFAs by their numbered headings and
// returns the set of line indices matched as item headings.
func splitLabelled(text string) ([]ParsedItem, map[int]bool) {
	lines := strings.Split(text, "\n")
	var items []ParsedItem
	takenLines := map[int]bool{}
	var cur *ParsedItem
	flush := func() {
		if cur == nil {
			return
		}
		cur.ExactText = strings.TrimSpace(cur.ExactText)
		if cur.ExactText == "" {
			cur = nil
			return
		}
		cur.SubParts = findSubParts(cur.ExactText)
		items = append(items, *cur)
		cur = nil
	}
	for i, line := range lines {
		if m := itemRe.FindStringSubmatch(strings.TrimSpace(line)); m != nil {
			takenLines[i] = true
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
			if stopsAtSignature(trim) {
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
	return items, takenLines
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
