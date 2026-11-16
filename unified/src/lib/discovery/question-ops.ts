/**
 * Pure helpers for staff split / merge of discovery questions (PRD-rogs-rfp
 * section 5). The route (`[setId]/questions`) does the DB work in a transaction;
 * everything here is data-in, data-out so it can be unit-tested.
 */

export interface OpQuestion {
  id: string;
  questionNumber: string;
  originalText: string;
  simplifiedText: string | null;
  questionType: string | null;
  isObjectionable: boolean | null;
  objectionGrounds: string | null;
  objectionText: string | null;
  objectionNote: string | null;
  subParts: unknown;
  answerType: string | null;
  validationHint: string | null;
  attorneyNotes: string | null;
  sortOrder: number;
}

/** "5" split 3 ways -> ["5a", "5b", "5c"]. Past 26 parts: "5aa", "5ab", ... */
export function splitNumbers(questionNumber: string, n: number): string[] {
  const letters = (i: number): string =>
    i < 26 ? String.fromCharCode(97 + i) : letters(Math.floor(i / 26) - 1) + letters(i % 26);
  return Array.from({ length: n }, (_, i) => `${questionNumber}${letters(i)}`);
}

/** Ids in their new order -> sort_order 1..n for the whole set. */
export function renumber(orderedIds: string[]): Array<{ id: string; sortOrder: number }> {
  return orderedIds.map((id, i) => ({ id, sortOrder: i + 1 }));
}

/**
 * True when `ids` (2+, no duplicates) form one contiguous run in the set's
 * sort_order sequence. `setOrder` is every question id in the set, sorted.
 */
export function isAdjacentRun(setOrder: string[], ids: string[]): boolean {
  if (ids.length < 2 || new Set(ids).size !== ids.length) return false;
  const positions = ids.map((id) => setOrder.indexOf(id));
  if (positions.includes(-1)) return false;
  positions.sort((a, b) => a - b);
  return positions.every((p, i) => i === 0 || p === positions[i - 1] + 1);
}

const joinText = (vals: Array<string | null>, sep: string): string | null => {
  const kept = vals.map((v) => v?.trim()).filter((v): v is string => !!v);
  return kept.length ? kept.join(sep) : null;
};

/** Union of comma/semicolon separated grounds, first-seen order, case-insensitive dedupe. */
export function unionGrounds(vals: Array<string | null>, maxLen = 100): string | null {
  const seen = new Map<string, string>();
  for (const v of vals) {
    for (const g of (v ?? "").split(/[,;]/).map((s) => s.trim()).filter(Boolean)) {
      if (!seen.has(g.toLowerCase())) seen.set(g.toLowerCase(), g);
    }
  }
  const out = [...seen.values()].join(", ");
  return out ? out.slice(0, maxLen) : null;
}

/**
 * Merge an adjacent run (already in sort order) into the fields of one question.
 * The first row survives; the caller writes these fields to it and deletes the rest.
 */
export function mergeFields(rows: OpQuestion[]) {
  const first = rows[0];
  const last = rows[rows.length - 1];
  const subParts = rows.flatMap((r) => (Array.isArray(r.subParts) ? r.subParts : []));
  return {
    questionNumber: `${first.questionNumber}–${last.questionNumber}`.slice(0, 100),
    originalText: rows.map((r) => r.originalText.trim()).join("\n\n"),
    simplifiedText: joinText(rows.map((r) => r.simplifiedText), "\n\n"),
    isObjectionable: rows.some((r) => !!r.isObjectionable),
    objectionGrounds: unionGrounds(rows.map((r) => r.objectionGrounds)),
    objectionText: joinText(rows.map((r) => r.objectionText), "\n\n"),
    objectionNote: joinText(rows.map((r) => r.objectionNote), "\n\n"),
    validationHint: joinText(rows.map((r) => r.validationHint), " "),
    attorneyNotes: joinText(rows.map((r) => r.attorneyNotes), "\n\n"),
    subParts: subParts.length ? subParts : null,
  };
}
