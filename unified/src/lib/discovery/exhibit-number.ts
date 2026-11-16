/**
 * Exhibit number rendering (PRD discovery-doc-handling, R3): pure, side-effect-free
 * functions only. No DB access here — the caller (PATCH /api/documents/[id]) owns
 * the transaction that reads matters.client_position / exhibit_next_ordinal and
 * writes documents.exhibit_number / exhibit_ordinal.
 *
 * Side derivation: numerals when the firm's client is petitioner/plaintiff, letters
 * when respondent/defendant. NULL/unset client_position or any other value means
 * "unknown side" — the caller must prompt rather than guess (R3 acceptance
 * criterion).
 *
 * Rendering is bijective base-26 for letters (A..Z, AA..AZ, BA..ZZ, AAA...) so
 * every ordinal >= 1 maps to a unique, never-colliding string — this is NOT
 * ordinary base-26 (which has no representation for "0" in each place and would
 * collide/skip). Numerals are the ordinal's decimal string.
 */

export type ExhibitSide = "numerals" | "letters";

const NUMERALS_POSITIONS = new Set(["petitioner", "plaintiff"]);
const LETTERS_POSITIONS = new Set(["respondent", "defendant"]);

/**
 * Derive the exhibit-numbering side from matters.client_position.
 * 'petitioner' | 'plaintiff' -> 'numerals'; 'respondent' | 'defendant' -> 'letters';
 * anything else (including null/undefined/unrecognized values) -> null.
 */
export function sideFromClientPosition(
  cp: string | null | undefined,
): ExhibitSide | null {
  if (cp == null) return null;
  if (NUMERALS_POSITIONS.has(cp)) return "numerals";
  if (LETTERS_POSITIONS.has(cp)) return "letters";
  return null;
}

/**
 * Render a frozen exhibit number for a given side and 1-based ordinal.
 *   numerals: 1 -> "1", 10 -> "10", 100 -> "100"
 *   letters (bijective base-26, UPPERCASE): 1 -> "A", 26 -> "Z", 27 -> "AA",
 *     28 -> "AB", 52 -> "AZ", 53 -> "BA", 702 -> "ZZ", 703 -> "AAA"
 * Throws if ordinal is not an integer >= 1.
 */
export function renderExhibitNumber(side: ExhibitSide, ordinal: number): string {
  if (!Number.isInteger(ordinal) || ordinal < 1) {
    throw new Error(`renderExhibitNumber: ordinal must be an integer >= 1, got ${ordinal}`);
  }
  if (side === "numerals") return String(ordinal);

  // Bijective base-26: repeatedly take (n-1) mod 26 as the next letter (from the
  // right), then floor((n-1)/26) as the remaining value. Unlike plain base-26,
  // there is no "zero" digit, which is exactly what makes 26 -> Z and
  // 27 -> AA (not "A0"/"10") fall out correctly.
  let n = ordinal;
  let out = "";
  while (n > 0) {
    n -= 1;
    const rem = n % 26;
    out = String.fromCharCode(65 + rem) + out;
    n = Math.floor(n / 26);
  }
  return out;
}
