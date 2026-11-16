/**
 * Answers received (opposing_answers) analysis: the shape stored on
 * discovery_sets.analysis and the pure builders that turn it into outgoing
 * document inputs (PRD-rogs-rfp-discovery section 9).
 *
 * No server imports: the set screen bundles this file.
 *
 * Candor is internal and speculative. The outgoing builders below (motion,
 * Golden Rule letter, people CSV) never read `candor`; tests hold that line.
 */

export const CANDOR_LABEL = "Internal: speculative";

export type PassStatus = "pending" | "done" | "failed";

export interface PassState {
  status: PassStatus;
  error?: string;
  finishedAt?: string;
}

export interface SplitItem {
  number: string;
  question: string;
  answer: string;
  /** No ANSWER:/RESPONSE: marker found: `question` holds the whole section. */
  combined?: boolean;
}

export interface InventoryItem {
  question_number: string;
  state: "answered" | "objected" | "blank";
  objection: { grounds: string; text: string } | null;
  answer_summary: string;
}

export interface SufficiencyItem {
  question_number: string;
  meets_call: boolean;
  completeness: "complete" | "partial" | "evasive" | "refused";
  missing: string;
  why: string;
}

export interface Conflict {
  kind: string;
  description: string;
  a: { question_number: string; quote: string };
  b: { question_number: string; quote: string };
}

export interface CandorItem {
  question_number: string;
  quote: string;
  reason: string;
}

export interface LegacyFlag {
  type: string;
  description: string;
  related_questions: string[];
}

export interface OpposingAnalysis {
  split?: PassState & { items?: SplitItem[] };
  inventory?: PassState & { items?: InventoryItem[] };
  people?: PassState & { count?: number; conflictFlags?: LegacyFlag[] };
  sufficiency?: PassState & { items?: SufficiencyItem[] };
  consistency?: PassState & { items?: Conflict[] };
  candor?: PassState & { items?: CandorItem[]; label?: string };
  report?: PassState & { documentId?: string | null };
  // Legacy keys (email-sections route, matter discovery list, training corpus).
  disclosures?: Array<{ question_number: string; summary: string; completeness: string }>;
  objections?: Array<{ question_number: string; grounds: string; text: string }>;
  flags?: LegacyFlag[];
  overall_assessment?: string;
}

export const PASS_NAMES = ["split", "inventory", "people", "sufficiency", "consistency", "candor"] as const;
export type PassName = (typeof PASS_NAMES)[number];

/** Old readers keep working: map the passes onto disclosures/objections/flags/overall_assessment. */
export function legacyKeys(a: OpposingAnalysis): Required<
  Pick<OpposingAnalysis, "disclosures" | "objections" | "flags" | "overall_assessment">
> {
  const inv = a.inventory?.items ?? [];
  const suff = a.sufficiency?.items ?? [];
  const summary = new Map(inv.map((i) => [i.question_number, i.answer_summary]));
  const conflicts = a.consistency?.items ?? [];
  const objected = inv.filter((i) => i.objection);
  const blank = inv.filter((i) => i.state === "blank").length;
  const deficient = suff.filter((s) => !s.meets_call).length;
  return {
    disclosures: suff.map((s) => ({
      question_number: s.question_number,
      summary: summary.get(s.question_number) || s.missing || "",
      completeness: s.completeness,
    })),
    objections: objected.map((i) => ({
      question_number: i.question_number,
      grounds: i.objection!.grounds,
      text: i.objection!.text,
    })),
    flags: [
      ...conflicts.map((c) => ({
        type: "inconsistency",
        description: c.description,
        related_questions: [c.a.question_number, c.b.question_number],
      })),
      ...(a.people?.conflictFlags ?? []),
    ],
    overall_assessment:
      `${a.split?.items?.length ?? 0} questions: ${inv.length - objected.length - blank} answered, ` +
      `${objected.length} objected, ${blank} blank. ${deficient} answers fall short of the question; ` +
      `${conflicts.length} conflicts between answers.`,
  };
}

/**
 * The model can call an answered item "blank". Deterministic guard: an item whose split
 * answer text is non-empty is never blank (objected if it carries an objection, else
 * answered). A truly empty answer keeps whatever the model said.
 */
export function guardInventory(items: InventoryItem[], split: SplitItem[] | undefined): InventoryItem[] {
  const hasAnswer = new Set((split ?? []).filter((s) => s.answer.trim()).map((s) => s.number));
  return items.map((i) =>
    i.state === "blank" && hasAnswer.has(i.question_number) ? { ...i, state: i.objection ? "objected" : "answered" } : i,
  );
}

// --- Outgoing builders (never read candor) ---

export interface MotionSections {
  deficiencies: Array<{ question_number: string; summary: string; completeness: string; question_text: string }>;
  objections: Array<{
    question_number: string;
    grounds: string;
    text: string;
    question_text: string;
    answer_text: string;
  }>;
}

/** Drafts print their own label, so drop the question's "REQUEST FOR PRODUCTION NO. 2:" / "INTERROGATORY NO. 1:" lead-in. */
export function stripNumberHeading(text: string): string {
  return text.replace(/^\s*(?:INTERROGATOR(?:Y|IES)|REQUEST(?:\s+FOR\s+(?:PRODUCTION|ADMISSION))?)\s+(?:NO\.?|#|NUMBER)\s*\d+\s*[:.)\-]?\s*/i, "");
}

/** Count I: blank or short answers (not objected). Count II: one section per objected question. */
export function motionSections(a: Pick<OpposingAnalysis, "split" | "inventory" | "sufficiency">): MotionSections {
  const q = new Map((a.split?.items ?? []).map((s) => [s.number, { ...s, question: stripNumberHeading(s.question) }]));
  const inv = guardInventory(a.inventory?.items ?? [], a.split?.items);
  const objectedNums = new Set(inv.filter((i) => i.objection).map((i) => i.question_number));
  const deficiencies: MotionSections["deficiencies"] = [];
  const seen = new Set<string>();
  for (const i of inv) {
    if (i.state !== "blank" || objectedNums.has(i.question_number)) continue;
    seen.add(i.question_number);
    deficiencies.push({
      question_number: i.question_number,
      summary: "No answer was provided.",
      completeness: "refused",
      question_text: q.get(i.question_number)?.question ?? "",
    });
  }
  for (const s of a.sufficiency?.items ?? []) {
    if (s.meets_call || seen.has(s.question_number) || objectedNums.has(s.question_number)) continue;
    seen.add(s.question_number);
    deficiencies.push({
      question_number: s.question_number,
      summary: [s.missing && `Missing: ${s.missing.replace(/\.\s*$/, "")}.`, s.why].filter(Boolean).join(" "),
      completeness: s.completeness,
      question_text: q.get(s.question_number)?.question ?? "",
    });
  }
  const objections = inv
    .filter((i) => i.objection)
    .map((i) => ({
      question_number: i.question_number,
      grounds: i.objection!.grounds,
      text: i.objection!.text,
      question_text: q.get(i.question_number)?.question ?? "",
      answer_text: q.get(i.question_number)?.answer ?? "",
    }));
  return { deficiencies, objections };
}

export interface LetterItem {
  question_number: string;
  question_text: string;
  problem: "unanswered" | "incomplete";
  missing: string;
}

/** Golden Rule letter list: each unanswered and each incomplete answer. */
export function letterItems(a: Pick<OpposingAnalysis, "split" | "inventory" | "sufficiency">): LetterItem[] {
  const q = new Map((a.split?.items ?? []).map((s) => [s.number, stripNumberHeading(s.question)]));
  const out: LetterItem[] = [];
  const seen = new Set<string>();
  for (const i of guardInventory(a.inventory?.items ?? [], a.split?.items)) {
    if (i.state !== "blank") continue;
    seen.add(i.question_number);
    out.push({ question_number: i.question_number, question_text: q.get(i.question_number) ?? "", problem: "unanswered", missing: "" });
  }
  for (const s of a.sufficiency?.items ?? []) {
    if (s.meets_call || seen.has(s.question_number)) continue;
    seen.add(s.question_number);
    out.push({
      question_number: s.question_number,
      question_text: q.get(s.question_number) ?? "",
      problem: "incomplete",
      missing: s.missing || s.why,
    });
  }
  return out.sort((x, y) => x.question_number.localeCompare(y.question_number, undefined, { numeric: true }));
}

// --- People ---

export interface ContactAddress {
  line1?: string | null;
  line2?: string | null;
  city?: string | null;
  state?: string | null;
  zip?: string | null;
}

export interface PersonContact {
  address: ContactAddress | string | null;
  phone: string | null;
  email: string | null;
}

export function formatAddress(a: PersonContact["address"] | undefined): string {
  if (!a) return "";
  if (typeof a === "string") return a.trim();
  const cityLine = [a.city, [a.state, a.zip].filter(Boolean).join(" ")].filter(Boolean).join(", ");
  return [a.line1, a.line2, cityLine].filter((s) => s && String(s).trim()).join(", ");
}

export interface PersonRow {
  entityName: string;
  role: string | null;
  context: string | null;
  firstMentionedIn: string | null;
  contactInfo: unknown;
  flags: unknown;
  contactId?: string | null;
}

export function contactOf(row: { contactInfo?: unknown }): PersonContact {
  const c = (row.contactInfo && typeof row.contactInfo === "object" ? row.contactInfo : {}) as Partial<PersonContact>;
  return { address: c.address ?? null, phone: c.phone ?? null, email: c.email ?? null };
}

export function quoteOf(row: { flags?: unknown }): string {
  const f = row.flags as { quote?: unknown } | null;
  return f && typeof f.quote === "string" ? f.quote : "";
}

/** One CSV cell: RFC 4180 quoting, and a leading ' on formula starters (text came from the other side). */
export function csvCell(v: unknown): string {
  let s = v == null ? "" : String(v);
  if (/^[=+\-@\t\r]/.test(s)) s = `'${s}`;
  return /[",\r\n]/.test(s) ? `"${s.replace(/"/g, '""')}"` : s;
}

export const PEOPLE_COLUMNS = ["Name", "Relationship", "Who they are", "Question", "Quote", "Address", "Phone", "Email", "In contacts"];

export function peopleCsv(rows: PersonRow[]): string {
  const lines = [PEOPLE_COLUMNS.map(csvCell).join(",")];
  for (const r of rows) {
    const c = contactOf(r);
    lines.push(
      [r.entityName, r.role, r.context, r.firstMentionedIn, quoteOf(r), formatAddress(c.address), c.phone, c.email, r.contactId ? "yes" : "no"]
        .map(csvCell)
        .join(","),
    );
  }
  return lines.join("\r\n") + "\r\n";
}
