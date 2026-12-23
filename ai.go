package discovery

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
)

// The AI side of processing follows Unified's RogsRFP approach: each task gets its own
// system prompt that names the exact JSON it must return, and the user prompt carries the
// document's definitions and instructions, then the items. Every call is a core
// createAiCall (input.system and input.prompt), so the firm picks the model per task.

const promptMetadata = `You are a legal document analyst. Read the discovery document and pull out its metadata.

Fields:
- "title": the formal title of the document as written (for example "Plaintiff's First Set of Interrogatories").
- "type": one of "interrogatories", "requests_for_production", "requests_for_admission" or "mixed" (more than one kind of item).
- "serving_party": the party who served the document ("Plaintiff", "Respondent", or the party's name when the document gives it).
- "date_served": the date the document was served, as YYYY-MM-DD. Look at the certificate of service, "served on" or "dated" lines.
- "service_method": how the certificate of service says it was served: "mail" (postal mail, such as U.S. mail or first class mail), "electronic" (service by email or another electronic service method), "hand", "fax" or "other". Filing electronically and listing an email address do not establish electronic service.

Respond with ONLY a JSON object, no markdown fences and no prose:
{"title": "string or null", "type": "interrogatories|requests_for_production|requests_for_admission|mixed|null", "serving_party": "string or null", "date_served": "YYYY-MM-DD or null", "service_method": "mail|electronic|hand|fax|other|null"}

Use null for any field the document does not state. Never guess.`

const promptQuestions = `You are a legal document analyst who works on civil discovery. You receive the document's definitions and instructions (when it has them) and a list of numbered items, each with its exact text. Analyze every item.

For each item give:
1. "plain_text": the item rewritten for the client in plain, everyday words. Shorter than the original, no legal terms, and it keeps what is being asked. Sum up any sub-parts. Write it as a direct question or instruction to the client.
2. "answer_type": one of "text" (a written answer), "yes_no", "date", "document_upload" (documents or things to produce) or "list".
3. "validation_hint": what a complete answer must contain, for the person who checks it. Apply the document's own definitions and instructions as written: when the item uses a defined word such as "identify" or "document", say what the definition requires.
4. "objection_flags": the objection keys that apply, chosen ONLY from this list: {{keys}}. An empty list when none applies. Never use any other word.

Respond with ONLY a JSON object, no markdown fences and no prose:
{"questions": [{"number": "1", "plain_text": "...", "answer_type": "text", "validation_hint": "...", "objection_flags": ["compound"]}]}

One entry per item you were given, with the item's number exactly as given. Do not skip any.`

const promptValidate = `You check whether a client's answer fully responds to a discovery question, read through the document's own definitions and instructions.

Do both checks every time:
(a) The call of the question. Break the question into every element it asks for and check that the answer supplies each one, for every item it covers. "Every address in the past five years" needs the full street address and the dates for each address, covering all five years.
(b) The document's definitions and instructions, as written. When the question uses a defined word, read the question with the definition put in its place and require what the definition requires. If "identify" means full name, address, telephone number and relationship, then names alone fall short.

Rules:
- Catch incomplete answers now so the attorney does not have to chase the client later.
- "N/A" or "does not apply" is a complete answer when the question does not apply to the client.
- Every sub-part must be answered.
- Write the message for a client who is not a lawyer: plain words, no legal terms, no citations.

Status:
- "pass": the answer covers everything the question asks.
- "needs_attention": the answer covers part of it; something specific is missing.
- "fail": the answer does not respond to the question in any real way.

Respond with ONLY a JSON object, no markdown fences and no prose:
{"status": "pass|needs_attention|fail", "message": "plain feedback for the client", "missing": "Missing: one short line naming what is missing, or null when the status is pass"}

"missing" is one short line that starts with "Missing: " whenever the status is needs_attention or fail.`

const promptInventory = `You are a legal discovery analyst. You are reading the OTHER side's answers to discovery the firm served. You receive the document's definitions and instructions (when it has them), then a list of items, each with the question as served and the answer.

For EVERY item decide its state:
- "answered": a real answer and no objection.
- "objected": an objection to all or part of the question, including "objection, without waiving" followed by an answer.
- "blank": no answer, a placeholder, "will supplement", or an answer that says nothing.

When the state is "objected", give the grounds in a few words and copy the objection text exactly.

Respond with ONLY a JSON object, no markdown fences and no prose:
{"items": [{"question_number": "1", "state": "answered|objected|blank", "objection": null, "answer_summary": "one sentence on what the answer discloses"}, {"question_number": "2", "state": "objected", "objection": {"grounds": "overly broad", "text": "exact objection text"}, "answer_summary": "..."}]}

One entry per item, with the item's number exactly as given.`

const promptPeople = `You are a legal discovery analyst. You are reading the OTHER side's answers to discovery. The firm will use your list to schedule interviews and subpoenas.

List EVERY person and EVERY organization (business, agency, lab, bank, school and the like) named anywhere in the answers. Places are not organizations. For each one give:
- "name": the full name as written.
- "kind": "person" or "organization".
- "question_number": the item where it first appears.
- "quote": the exact words from the answer where it is named.
- "role_hint": who or what it is and how it relates to the parties, in a few words.
- "contact": any address, phone or email the answers give for it, as one line, or "" when none is given.

Respond with ONLY a JSON object, no markdown fences and no prose:
{"people": [{"name": "...", "kind": "person|organization", "question_number": "4", "quote": "...", "role_hint": "...", "contact": "..."}]}

Only what the answers state; never guess contact details. List each one once. Leave out the attorneys who sign the document unless the answers name them as witnesses.`

const promptSufficiency = `You are a legal discovery analyst. You check whether the OTHER side's answers meet the call of each question. Your findings go into a deficiency list, a motion to compel and a Golden Rule letter, so be precise and fair.

For EACH item do both checks: (a) every element the question asks for, for every item it covers; (b) the document's own definitions and instructions, applied as written.

Completeness: "complete", "partial" (some information, not all), "evasive" (technically responds but avoids the information) or "refused" (declined, by objection or otherwise). A real "none" can be complete.

Respond with ONLY a JSON object, no markdown fences and no prose:
{"items": [{"question_number": "3", "meets_call": false, "completeness": "partial", "missing": "dates of residence for each address", "why": "The question asks for each address and the dates; the answer lists two towns and no dates."}]}

One entry per item. "missing" and "why" are empty strings when meets_call is true. Write them so they can be quoted to opposing counsel: factual, no guesses about motive, no words like "evasive" or "dishonest".`

const promptConsistency = `You are a legal discovery analyst. Find conflicts in stated facts ACROSS the other side's answers: dates, amounts, names and places that cannot all be true. A conflict inside one answer counts too (use the same item number twice).

For each conflict quote BOTH passages exactly, with their item numbers.

Respond with ONLY a JSON object, no markdown fences and no prose:
{"conflicts": [{"kind": "date|amount|name|place|other", "description": "what conflicts and why it matters", "a": {"question_number": "4", "quote": "exact words"}, "b": {"question_number": "12", "quote": "exact words"}}]}

Only real conflicts in stated facts; a difference in detail is not a conflict. An empty list when there are none.`

const promptCandor = `You help an attorney with an INTERNAL, SPECULATIVE read of the other side's discovery answers. This never leaves the firm.

Flag answers that read as evasive: answering a narrower question than the one asked, "to my knowledge" or "I don't recall" on things a person would remember, shifting time frames, lawyerly hedges in a fact answer, answering about one item when all were asked for.

Respond with ONLY a JSON object, no markdown fences and no prose:
{"items": [{"question_number": "7", "quote": "exact words from the answer", "reason": "one or two plain sentences"}]}

Only flag what the words support. An empty list when nothing reads as evasive.`

const promptAdmissions = `You are a legal discovery analyst. You read the OTHER side's answers to find admissions: facts the answering party concedes that help the firm's client. That includes a request for admission answered "admitted" or admitted in part, and any answer that concedes a fact in the firm's favor (a date, an amount, a delivery, a payment, a defect, a conversation, a document).

For each admission give the item number, the exact words, and the fact admitted in one plain sentence.

Respond with ONLY a JSON object, no markdown fences and no prose:
{"admissions": [{"question_number": "8", "quote": "exact words from the answer", "fact": "the fact admitted"}]}

Quotes must be copied exactly. An empty list when there are none.`

// systemPrompt returns a task's system prompt. The questions prompt lists the firm's
// active objection keys so the model can only pick from the library.
func systemPrompt(task string, keys []string) string {
	switch task {
	case aiTaskMetadata:
		return promptMetadata
	case aiTaskQuestions:
		return strings.ReplaceAll(promptQuestions, "{{keys}}", strings.Join(keys, ", "))
	case aiTaskValidate:
		return promptValidate
	case aiTaskInventory:
		return promptInventory
	case aiTaskPeople:
		return promptPeople
	case aiTaskSufficiency:
		return promptSufficiency
	case aiTaskConsistency:
		return promptConsistency
	case aiTaskCandor:
		return promptCandor
	case aiTaskAdmissions:
		return promptAdmissions
	}
	return ""
}

// contextBlock is the definitions and instructions part of a user prompt.
func contextBlock(defs, ins string) string {
	var b strings.Builder
	if strings.TrimSpace(defs) != "" {
		b.WriteString("<definitions>\n" + defs + "\n</definitions>\n\n")
	}
	if strings.TrimSpace(ins) != "" {
		b.WriteString("<instructions>\n" + ins + "\n</instructions>\n\n")
	}
	return b.String()
}

var errNoJSON = errors.New("the model did not return JSON")

// jsonFence matches a Markdown code fence a model sometimes wraps its JSON in.
var jsonFence = regexp.MustCompile("(?s)^```[a-zA-Z]*\\s*(.*?)\\s*```$")

// cleanJSON strips code fences and any prose around the JSON value.
func cleanJSON(out string) string {
	s := strings.TrimSpace(out)
	if m := jsonFence.FindStringSubmatch(s); m != nil {
		s = strings.TrimSpace(m[one])
	}
	start := strings.IndexAny(s, "{[")
	if start < zero {
		return ""
	}
	end := strings.LastIndexAny(s, "}]")
	if end < start {
		return ""
	}
	return s[start : end+one]
}

// aiJSON runs one AI task and decodes its JSON answer into out. An empty or unparseable
// answer is an error, so the pass that asked shows Retry instead of passing silently.
func (s *Server) aiJSON(ctx context.Context, tok, task, matterID, system, prompt string, out any) error {
	raw, err := s.aiCall(ctx, tok, task, matterID, map[string]any{"system": system, "prompt": prompt})
	if err != nil {
		return err
	}
	body := cleanJSON(raw)
	if body == "" {
		return errNoJSON
	}
	if err := json.Unmarshal([]byte(body), out); err != nil {
		return fmt.Errorf("%w: %v", errNoJSON, err)
	}
	return nil
}

// flexString decodes a JSON string, number or null into a string (models write numbers
// for item numbers now and then).
type flexString string

func (f *flexString) UnmarshalJSON(b []byte) error {
	var v any
	if err := json.Unmarshal(b, &v); err != nil {
		return err
	}
	switch x := v.(type) {
	case nil:
		*f = ""
	case string:
		*f = flexString(x)
	case float64:
		*f = flexString(strings.TrimSuffix(fmt.Sprintf("%v", x), ".0"))
	default:
		*f = flexString(fmt.Sprint(x))
	}
	return nil
}

func (f flexString) String() string {
	s := strings.TrimSpace(string(f))
	if strings.EqualFold(s, "null") {
		return ""
	}
	return s
}

// metadataAnswer is the discovery_metadata answer.
type metadataAnswer struct {
	Title        flexString `json:"title"`
	Type         flexString `json:"type"`
	ServingParty flexString `json:"serving_party"`
	DateServed   flexString `json:"date_served"`
	// ServiceMethod is how the certificate of service says it was served. Answers from
	// before it was asked have none, and read as unknown.
	ServiceMethod flexString `json:"service_method"`
}

var setTypes = map[string]string{
	"interrogatories": "interrogatories", "requests_for_production": "requests_for_production",
	"rfp": "requests_for_production", "requests_for_admission": "requests_for_admission",
	"rfa": "requests_for_admission", "mixed": "mixed",
}

// setType returns the module's set type for the model's word, or "".
func (m metadataAnswer) setType() string { return setTypes[strings.ToLower(m.Type.String())] }

// dateServed returns the served date, or false when the model gave none or a bad one.
func (m metadataAnswer) dateServed() (time.Time, bool) {
	d, err := time.Parse(time.DateOnly, m.DateServed.String())
	return d, err == nil
}

// questionAnswer is one item of the discovery_questions answer.
type questionAnswer struct {
	Number         flexString   `json:"number"`
	PlainText      flexString   `json:"plain_text"`
	AnswerType     flexString   `json:"answer_type"`
	ValidationHint flexString   `json:"validation_hint"`
	ObjectionFlags []flexString `json:"objection_flags"`
}

var answerTypes = map[string]bool{"text": true, "yes_no": true, "date": true, "document_upload": true, "list": true}

func (q questionAnswer) flags() []string {
	var out []string
	for _, f := range q.ObjectionFlags {
		for _, part := range strings.Split(f.String(), ",") {
			if p := strings.TrimSpace(part); p != "" {
				out = append(out, p)
			}
		}
	}
	return out
}

// chunkItems splits items into runs of size n (the chunk_size setting).
func chunkItems[T any](items []T, n int) [][]T {
	if n < one {
		n = len(items)
	}
	var out [][]T
	for len(items) > zero {
		k := n
		if k > len(items) {
			k = len(items)
		}
		out = append(out, items[:k])
		items = items[k:]
	}
	return out
}

// renderRequestItems is the item list of a discovery_questions prompt.
func renderRequestItems(items []ParsedItem) string {
	var b strings.Builder
	for _, it := range items {
		b.WriteString("<item number=\"" + it.Number + "\">\n" + it.ExactText + "\n</item>\n")
	}
	return b.String()
}
