package discovery

import (
	"fmt"
	"path"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Firm checklists come from a dropped .txt or .ts file (PRD-2 section 9). Both are read
// as data. A .ts file is never run: a small tokenizer reads one exported object literal
// (strings, lists, objects, identifier keys, trailing commas and comments) and refuses
// anything else with the line it found it on.

// Fixed sizes for a checklist, named per MODULE-KIT.md.
var (
	fallbackChecklistUploadMB = one       // 1 MiB, the checklist_upload_max_mb default
	checklistMaxItems         = one << 9  // 512 items
	checklistTitleMax         = one << 8  // 256 characters
	checklistItemMax          = one << 13 // 8192 characters
)

// checklistItem is one item: the text the client sees as the request, and an optional
// plain-language version shown above it.
type checklistItem struct {
	Text  string `json:"text"`
	Plain string `json:"plain,omitempty"`
}

// parsedChecklist is what a checklist file holds.
type parsedChecklist struct {
	Title string          `json:"title"`
	Items []checklistItem `json:"items"`
	Kind  string          `json:"kind"` // txt or ts
}

// checklistError is a refusal that names the line it is about (0 for the whole file).
type checklistError struct {
	Line int
	Msg  string
}

func (e *checklistError) Error() string {
	if e.Line > zero {
		return "Line " + strconv.Itoa(e.Line) + ": " + e.Msg
	}
	return e.Msg
}

func lineErr(line int, format string, args ...any) error {
	return &checklistError{Line: line, Msg: fmt.Sprintf(format, args...)}
}

// checklistKind is txt or ts from the file name, or "" for any other file.
func checklistKind(name string) string {
	switch strings.ToLower(path.Ext(name)) {
	case ".txt":
		return "txt"
	case ".ts":
		return "ts"
	}
	return ""
}

// parseChecklistFile reads a dropped checklist file by its name's extension. When
// maxBytes is positive, files larger than maxBytes are refused.
func parseChecklistFile(name string, data []byte, maxBytes int64) (parsedChecklist, error) {
	kind := checklistKind(name)
	if kind == "" {
		return parsedChecklist{}, lineErr(zero, "Drop a .txt or .ts file.")
	}
	if maxBytes > int64(zero) && int64(len(data)) > maxBytes {
		return parsedChecklist{}, lineErr(zero, "The file is too large for a checklist.")
	}
	if !utf8.Valid(data) {
		return parsedChecklist{}, lineErr(zero, "The file is not plain text. Save it as UTF-8 text and drop it again.")
	}
	src := strings.TrimPrefix(string(data), "\ufeff")
	src = strings.ReplaceAll(strings.ReplaceAll(src, "\r\n", "\n"), "\r", "\n")
	var (
		c   parsedChecklist
		err error
	)
	if kind == "txt" {
		c, err = parseChecklistText(src)
	} else {
		c, err = parseChecklistTS(src)
	}
	if err != nil {
		return parsedChecklist{}, err
	}
	c.Kind = kind
	return c, nil
}

// parseChecklistText reads a .txt checklist: the title on the first line, then one item
// per line. Blank lines are skipped. An item may end with " | " and a plain version.
func parseChecklistText(src string) (parsedChecklist, error) {
	var c parsedChecklist
	titleLine := zero
	for i, raw := range strings.Split(src, "\n") {
		n := i + one
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		if titleLine == zero {
			titleLine = n
			c.Title = line
			continue
		}
		text, plain := line, ""
		switch {
		case strings.HasPrefix(line, "|"):
			text = ""
		case strings.HasSuffix(line, " |"):
			text = strings.TrimSpace(strings.TrimSuffix(line, "|"))
		default:
			if t, p, ok := strings.Cut(line, " | "); ok {
				text, plain = strings.TrimSpace(t), strings.TrimSpace(p)
			}
		}
		if text == "" {
			return parsedChecklist{}, lineErr(n, "the item has no text before the | mark.")
		}
		if err := addChecklistItem(&c, n, text, plain); err != nil {
			return parsedChecklist{}, err
		}
	}
	return finishChecklist(c, titleLine)
}

func addChecklistItem(c *parsedChecklist, line int, text, plain string) error {
	if utf8.RuneCountInString(text) > checklistItemMax || utf8.RuneCountInString(plain) > checklistItemMax {
		return lineErr(line, "the item is too long.")
	}
	if len(c.Items) >= checklistMaxItems {
		return lineErr(line, "a checklist holds at most %d items.", checklistMaxItems)
	}
	c.Items = append(c.Items, checklistItem{Text: text, Plain: plain})
	return nil
}

func finishChecklist(c parsedChecklist, titleLine int) (parsedChecklist, error) {
	c.Title = strings.TrimSpace(c.Title)
	if c.Title == "" {
		return parsedChecklist{}, lineErr(zero, "The file is empty. Put the title on the first line and one item on each line after it.")
	}
	if utf8.RuneCountInString(c.Title) > checklistTitleMax {
		return parsedChecklist{}, lineErr(titleLine, "the title is too long.")
	}
	if len(c.Items) < one {
		return parsedChecklist{}, lineErr(zero, "The checklist has a title but no items. Put one item on each line after the title.")
	}
	return c, nil
}

// The .ts reader.

type tsKind int

const (
	tsEOF tsKind = iota
	tsPunct
	tsString
	tsIdent
	tsOther
)

type tsToken struct {
	Kind tsKind
	Text string // the punctuation, the identifier, or the string's value
	Line int
}

// tsLex splits a .ts checklist into tokens. Comments and white space are dropped. It
// refuses a template string with ${...} and any character outside the subset.
func tsLex(src string) ([]tsToken, error) {
	var out []tsToken
	line := one
	i := zero
	for i < len(src) {
		r, size := utf8.DecodeRuneInString(src[i:])
		switch {
		case r == '\n':
			line++
			i += size
		case unicode.IsSpace(r):
			i += size
		case strings.HasPrefix(src[i:], "//"):
			for i < len(src) && src[i] != '\n' {
				i++
			}
		case strings.HasPrefix(src[i:], "/*"):
			end := strings.Index(src[i+one+one:], "*/")
			if end < zero {
				return nil, lineErr(line, "a comment starts with /* and never ends with */.")
			}
			body := src[i : i+one+one+end+one+one]
			line += strings.Count(body, "\n")
			i += len(body)
		case strings.ContainsRune("{}[]:,;=", r):
			out = append(out, tsToken{Kind: tsPunct, Text: string(r), Line: line})
			i += size
		case r == '"' || r == '\'' || r == '`':
			start := line
			val, n, lines, err := tsReadString(src[i:], line)
			if err != nil {
				return nil, err
			}
			out = append(out, tsToken{Kind: tsString, Text: val, Line: start})
			line += lines
			i += n
		case r == '_' || r == '$' || unicode.IsLetter(r):
			j := i
			for j < len(src) {
				c, sz := utf8.DecodeRuneInString(src[j:])
				if c != '_' && c != '$' && !unicode.IsLetter(c) && !unicode.IsDigit(c) {
					break
				}
				j += sz
			}
			out = append(out, tsToken{Kind: tsIdent, Text: src[i:j], Line: line})
			i = j
		default:
			out = append(out, tsToken{Kind: tsOther, Text: string(r), Line: line})
			i += size
		}
	}
	return append(out, tsToken{Kind: tsEOF, Line: line}), nil
}

// tsReadString reads one quoted string at the start of s: its value, the bytes it used and
// the line breaks inside it. Single and double quotes end at the line's end; backticks
// may span lines but may not hold ${...}.
func tsReadString(s string, line int) (val string, n, lines int, err error) {
	q := s[zero]
	var b strings.Builder
	i := one
	for i < len(s) {
		c := s[i]
		switch {
		case c == q:
			return b.String(), i + one, lines, nil
		case c == '\n' && q != '`':
			return "", zero, zero, lineErr(line+lines, "a text in quotes has no closing quote on its line.")
		case c == '$' && q == '`' && i+one < len(s) && s[i+one] == '{':
			return "", zero, zero, lineErr(line+lines, "a template string with ${...} is not allowed. Write the text out in full.")
		case c == '\\':
			if i+one >= len(s) {
				return "", zero, zero, lineErr(line+lines, "a text in quotes ends with a backslash.")
			}
			used, text, nl, err := tsEscape(s[i+one:], line+lines)
			if err != nil {
				return "", zero, zero, err
			}
			b.WriteString(text)
			lines += nl
			i += one + used
		default:
			if c == '\n' {
				lines++
			}
			b.WriteByte(c)
			i++
		}
	}
	return "", zero, zero, lineErr(line, "a text in quotes has no closing quote.")
}

// tsEscape reads the escape after a backslash: the bytes it used, the text it stands for
// and whether it was a line break joining two lines.
func tsEscape(s string, line int) (used int, text string, newlines int, err error) {
	switch c := s[zero]; c {
	case 'n':
		return one, "\n", zero, nil
	case 't':
		return one, "\t", zero, nil
	case 'r':
		return one, "", zero, nil
	case 'b', 'f', 'v':
		return one, "", zero, nil
	case '0':
		return one, "", zero, nil
	case '\n':
		return one, "", one, nil
	case 'u':
		hex := ""
		used = one
		if strings.HasPrefix(s[one:], "{") {
			end := strings.IndexByte(s, '}')
			if end < zero {
				return zero, "", zero, lineErr(line, "a \\u{...} escape never closes.")
			}
			hex, used = s[one+one:end], end+one
		} else if len(s) >= one+(one<<2) {
			hex, used = s[one:one+(one<<2)], one+(one<<2)
		}
		cp, perr := strconv.ParseUint(hex, one<<4, one<<5)
		if hex == "" || perr != nil || !utf8.ValidRune(rune(cp)) {
			return zero, "", zero, lineErr(line, "a \\u escape is not a character.")
		}
		return used, string(rune(cp)), zero, nil
	case 'x':
		if len(s) < one+one+one {
			return zero, "", zero, lineErr(line, "a \\x escape needs two hex digits.")
		}
		cp, perr := strconv.ParseUint(s[one:one+one+one], one<<4, one<<3)
		if perr != nil {
			return zero, "", zero, lineErr(line, "a \\x escape needs two hex digits.")
		}
		return one + one + one, string(rune(cp)), zero, nil
	default:
		r, size := utf8.DecodeRuneInString(s)
		return size, string(r), zero, nil
	}
}

// tsValue is one value of the subset: a string, a list or an object.
type tsValue struct {
	Kind   string // string, list, object
	Str    string
	List   []tsValue
	Fields []tsField
	Line   int
}

type tsField struct {
	Key   string
	Line  int
	Value tsValue
}

type tsParser struct {
	toks []tsToken
	i    int
}

func (p *tsParser) peek() tsToken { return p.toks[p.i] }

func (p *tsParser) next() tsToken {
	t := p.toks[p.i]
	if t.Kind != tsEOF {
		p.i++
	}
	return t
}

func (p *tsParser) isPunct(s string) bool {
	t := p.peek()
	return t.Kind == tsPunct && t.Text == s
}

func (p *tsParser) isIdent(s string) bool {
	t := p.peek()
	return t.Kind == tsIdent && t.Text == s
}

// refuse explains why token t is outside the subset.
func (p *tsParser) refuse(t tsToken, want string) error {
	switch t.Kind {
	case tsEOF:
		return lineErr(t.Line, "the file ends before the checklist is complete. Check for a missing } or ].")
	case tsIdent:
		if t.Text == "import" || t.Text == "require" {
			return lineErr(t.Line, "%s is not allowed. The file can only export one checklist.", t.Text)
		}
		if p.i+one < len(p.toks) && p.toks[p.i+one].Kind == tsOther && p.toks[p.i+one].Text == "(" {
			return lineErr(t.Line, "a function call (%s) is not allowed. Write the text out in quotes.", t.Text)
		}
		return lineErr(t.Line, "%s is not allowed here. Put text in quotes.", t.Text)
	case tsOther:
		if t.Text == "(" || t.Text == ")" {
			return lineErr(t.Line, "a function call is not allowed. Write the text out in quotes.")
		}
		if t.Text == "." {
			return lineErr(t.Line, "a dot is not allowed outside quotes. Write the text out in quotes.")
		}
		return lineErr(t.Line, "%q is not allowed outside quotes. Discovery reads only text in quotes, lists and objects.", t.Text)
	}
	return lineErr(t.Line, "found %q where %s goes.", t.Text, want)
}

// parseChecklistTS reads a .ts checklist without running it:
//
//	export const checklist = { title: "...", items: [{ text: "...", plain: "..." }] }
//	export default { title: "...", items: [...] }
//
// An optional "as const" and semicolon may follow. Nothing else may be in the file.
func parseChecklistTS(src string) (parsedChecklist, error) {
	toks, err := tsLex(src)
	if err != nil {
		return parsedChecklist{}, err
	}
	p := &tsParser{toks: toks}
	if !p.isIdent("export") {
		if p.peek().Kind == tsEOF {
			return parsedChecklist{}, lineErr(zero, "The file is empty. Export one checklist object with a title and items.")
		}
		return parsedChecklist{}, p.refuseStart()
	}
	p.next()
	switch {
	case p.isIdent("default"):
		p.next()
	case p.isIdent("const"):
		p.next()
		if p.peek().Kind != tsIdent {
			return parsedChecklist{}, p.refuse(p.peek(), "a name")
		}
		p.next()
		if !p.isPunct("=") {
			return parsedChecklist{}, p.refuse(p.peek(), "=")
		}
		p.next()
	default:
		return parsedChecklist{}, lineErr(p.peek().Line, "write export const checklist = { ... } or export default { ... }.")
	}
	start := p.peek()
	v, err := p.value()
	if err != nil {
		return parsedChecklist{}, err
	}
	if v.Kind != "object" {
		return parsedChecklist{}, lineErr(start.Line, "the export must be an object with a title and items.")
	}
	if p.isIdent("as") {
		p.next()
		if !p.isIdent("const") {
			return parsedChecklist{}, p.refuse(p.peek(), "const")
		}
		p.next()
	}
	if p.isPunct(";") {
		p.next()
	}
	if t := p.peek(); t.Kind != tsEOF {
		if t.Kind == tsIdent && t.Text == "export" {
			return parsedChecklist{}, lineErr(t.Line, "the file exports more than one thing. Keep one checklist in each file.")
		}
		return parsedChecklist{}, p.refuse(t, "the end of the file")
	}
	return checklistFromTS(v)
}

// refuseStart explains what is wrong with a file that doesn't start with export.
func (p *tsParser) refuseStart() error {
	t := p.peek()
	if t.Kind == tsIdent && (t.Text == "import" || t.Text == "require") {
		return lineErr(t.Line, "%s is not allowed. The file can only export one checklist.", t.Text)
	}
	if t.Kind == tsIdent {
		return lineErr(t.Line, "the file must start with export. Discovery reads one exported checklist and runs nothing.")
	}
	return p.refuse(t, "export")
}

func (p *tsParser) value() (tsValue, error) {
	t := p.peek()
	switch {
	case t.Kind == tsString:
		p.next()
		return tsValue{Kind: "string", Str: t.Text, Line: t.Line}, nil
	case t.Kind == tsPunct && t.Text == "[":
		return p.list()
	case t.Kind == tsPunct && t.Text == "{":
		return p.object()
	}
	return tsValue{}, p.refuse(t, "a value")
}

func (p *tsParser) list() (tsValue, error) {
	open := p.next()
	v := tsValue{Kind: "list", Line: open.Line}
	for {
		if p.isPunct("]") {
			p.next()
			return v, nil
		}
		item, err := p.value()
		if err != nil {
			return tsValue{}, err
		}
		v.List = append(v.List, item)
		if p.isPunct(",") {
			p.next()
			continue
		}
		if !p.isPunct("]") {
			return tsValue{}, p.refuse(p.peek(), "a comma or ]")
		}
	}
}

func (p *tsParser) object() (tsValue, error) {
	open := p.next()
	v := tsValue{Kind: "object", Line: open.Line}
	seen := map[string]bool{}
	for {
		if p.isPunct("}") {
			p.next()
			return v, nil
		}
		k := p.peek()
		if k.Kind != tsIdent && k.Kind != tsString {
			if k.Kind == tsPunct && k.Text == "[" {
				return tsValue{}, lineErr(k.Line, "a computed key in [ ] is not allowed. Write the key as a plain name.")
			}
			return tsValue{}, p.refuse(k, "a key")
		}
		p.next()
		if !p.isPunct(":") {
			if t := p.peek(); t.Kind == tsOther && t.Text == "(" {
				return tsValue{}, lineErr(t.Line, "a function is not allowed. Write the text out in quotes.")
			}
			return tsValue{}, lineErr(k.Line, "%s needs a colon and a value after it.", k.Text)
		}
		p.next()
		if seen[k.Text] {
			return tsValue{}, lineErr(k.Line, "%s appears twice in the same object.", k.Text)
		}
		seen[k.Text] = true
		val, err := p.value()
		if err != nil {
			return tsValue{}, err
		}
		v.Fields = append(v.Fields, tsField{Key: k.Text, Line: k.Line, Value: val})
		if p.isPunct(",") {
			p.next()
			continue
		}
		if !p.isPunct("}") {
			return tsValue{}, p.refuse(p.peek(), "a comma or }")
		}
	}
}

// checklistFromTS reads the checklist out of the exported object.
func checklistFromTS(v tsValue) (parsedChecklist, error) {
	var c parsedChecklist
	titleLine := v.Line
	var items *tsValue
	for _, f := range v.Fields {
		switch f.Key {
		case "title":
			if f.Value.Kind != "string" {
				return parsedChecklist{}, lineErr(f.Line, "the title must be text in quotes.")
			}
			c.Title, titleLine = f.Value.Str, f.Line
		case "items":
			if f.Value.Kind != "list" {
				return parsedChecklist{}, lineErr(f.Line, "items must be a list in [ ].")
			}
			list := f.Value
			items = &list
		default:
			return parsedChecklist{}, lineErr(f.Line, "a checklist has a title and items only; take out %s.", f.Key)
		}
	}
	if strings.TrimSpace(c.Title) == "" {
		return parsedChecklist{}, lineErr(titleLine, "the checklist needs a title.")
	}
	if items == nil {
		return parsedChecklist{}, lineErr(v.Line, "the checklist needs items: a list of { text: \"...\" } objects.")
	}
	for _, it := range items.List {
		text, plain, err := tsItem(it)
		if err != nil {
			return parsedChecklist{}, err
		}
		if err := addChecklistItem(&c, it.Line, text, plain); err != nil {
			return parsedChecklist{}, err
		}
	}
	return finishChecklist(c, titleLine)
}

// tsItem is one item: a string, or an object with text and an optional plain.
func tsItem(v tsValue) (text, plain string, err error) {
	switch v.Kind {
	case "string":
		text = v.Str
	case "object":
		for _, f := range v.Fields {
			if f.Value.Kind != "string" {
				return "", "", lineErr(f.Line, "%s must be text in quotes.", f.Key)
			}
			switch f.Key {
			case "text":
				text = f.Value.Str
			case "plain":
				plain = f.Value.Str
			default:
				return "", "", lineErr(f.Line, "an item has text and plain only; take out %s.", f.Key)
			}
		}
	default:
		return "", "", lineErr(v.Line, "an item must be { text: \"...\" } or text in quotes.")
	}
	text, plain = strings.TrimSpace(text), strings.TrimSpace(plain)
	if text == "" {
		return "", "", lineErr(v.Line, "the item has no text.")
	}
	return text, plain, nil
}
