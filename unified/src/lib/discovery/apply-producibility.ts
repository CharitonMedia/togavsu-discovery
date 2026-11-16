import type { PoolClient } from "pg";
import { sideFromClientPosition, renderExhibitNumber } from "./exhibit-number";

/**
 * Shared producibility-apply transaction (PRD discovery-doc-handling R1/R3/R5/R7).
 *
 * Extracted verbatim (Stage 5) from the PATCH /api/documents/[id] producibility
 * branch (Stage 3) so a direct mark and a recommendation-accept
 * (POST /api/producibility-recommendations/[id]/resolve, Stage 5) apply the
 * identical write: discoverable fires exhibit auto-assignment (transactional
 * per-matter counter, idempotent on re-save, never reused/reordered);
 * privileged sets type/basis and retires any assigned exhibit number;
 * unreviewed clears both groups. Caller owns the transaction (BEGIN/COMMIT/
 * ROLLBACK) and must already hold a row lock on the target `documents` row
 * (both current call sites do: PATCH's own `cur = SELECT ... FOR UPDATE`, and
 * the resolve route's own `SELECT ... FOR UPDATE` before calling in) so the
 * exhibit counter read-then-increment below can never collide with a
 * concurrent mark. producibility_decided_by / producibility_decided_at are
 * always stamped to `staffId` (mirrors resolveLabelReview's decided-by
 * pattern). Never audited in v1 (mirrors doc-type/folder/discovery edits).
 */

export type ProducibilityStatus = "unreviewed" | "discoverable" | "privileged";

export interface ApplyProducibilityInput {
  documentId: string;
  matterId: string;
  /** documents.exhibit_ordinal as read by the caller's own row lock, before this call. */
  currentExhibitOrdinal: number | null;
  status: ProducibilityStatus;
  privilegeType?: string | null;
  privilegeBasis?: string | null;
  /**
   * Only consulted on the discoverable branch when matters.client_position is
   * still NULL. A validated ClientPosition slug ('plaintiff' | 'defendant' |
   * 'petitioner' | 'respondent'); anything else is treated as "not supplied".
   */
  clientPosition?: string | null;
  /** Staff acting; stamped to producibility_decided_by. */
  staffId: string;
}

export interface ApplyProducibilityResult {
  /**
   * true only when status === 'discoverable', the matter has no side yet, and
   * no clientPosition was supplied to resolve it. When true, NOTHING was
   * written by this call — the caller must ROLLBACK and surface 409
   * client_position_required (same contract PATCH has always had).
   */
  needsClientPosition: boolean;
  /** true only when this call assigned a brand-new exhibit ordinal (not an idempotent re-save that kept its existing number). Drives post-commit generateExhibitDerivative(). */
  freshlyAssignedExhibit: boolean;
  /** The document's resulting rendered exhibit number, or null (privileged/unreviewed, or blocked on needsClientPosition). */
  exhibitNumber: string | null;
  /** The document's resulting exhibit ordinal, or null. */
  exhibitOrdinal: number | null;
}

export async function applyProducibility(
  conn: PoolClient,
  input: ApplyProducibilityInput,
): Promise<ApplyProducibilityResult> {
  const { documentId, matterId, status, staffId } = input;

  if (status === "discoverable") {
    const matterRow = await conn.query(`SELECT client_position FROM matters WHERE id = $1`, [matterId]);
    let side = sideFromClientPosition(matterRow.rows[0]?.client_position ?? null);
    if (side === null) {
      if (input.clientPosition) {
        await conn.query(`UPDATE matters SET client_position = $1, updated_at = NOW() WHERE id = $2`, [
          input.clientPosition,
          matterId,
        ]);
        side = sideFromClientPosition(input.clientPosition);
      } else {
        return { needsClientPosition: true, freshlyAssignedExhibit: false, exhibitNumber: null, exhibitOrdinal: null };
      }
    }

    // Idempotent: an already-assigned ordinal is kept (never renumbered on
    // re-save). Only a document with no ordinal yet reads-and-increments the
    // per-matter counter, transactionally (FOR UPDATE guards concurrent marks).
    const existingOrdinal = input.currentExhibitOrdinal;
    let ordinal: number;
    let freshlyAssignedExhibit = false;
    if (existingOrdinal === null) {
      const ctr = await conn.query(`SELECT exhibit_next_ordinal FROM matters WHERE id = $1 FOR UPDATE`, [matterId]);
      ordinal = ctr.rows[0].exhibit_next_ordinal;
      await conn.query(`UPDATE matters SET exhibit_next_ordinal = $1, updated_at = NOW() WHERE id = $2`, [
        ordinal + 1,
        matterId,
      ]);
      freshlyAssignedExhibit = true;
    } else {
      ordinal = existingOrdinal;
    }
    const exhibitNumber = renderExhibitNumber(side as "numerals" | "letters", ordinal);
    await conn.query(
      `UPDATE documents
          SET producibility = 'discoverable',
              privilege_type = NULL,
              privilege_basis = NULL,
              exhibit_ordinal = $1,
              exhibit_number = $2,
              exhibit_assigned_at = COALESCE(exhibit_assigned_at, NOW()),
              producibility_decided_by = $3,
              producibility_decided_at = NOW(),
              updated_at = NOW()
        WHERE id = $4`,
      [ordinal, exhibitNumber, staffId, documentId],
    );
    return { needsClientPosition: false, freshlyAssignedExhibit, exhibitNumber, exhibitOrdinal: ordinal };
  }

  if (status === "privileged") {
    // Retiring any assigned exhibit number is intended (R5): the ordinal is
    // never reissued and matters.exhibit_next_ordinal is NOT rolled back.
    await conn.query(
      `UPDATE documents
          SET producibility = 'privileged',
              privilege_type = $1,
              privilege_basis = $2,
              exhibit_number = NULL,
              exhibit_ordinal = NULL,
              exhibit_assigned_at = NULL,
              exhibit_file_ref = NULL,
              producibility_decided_by = $3,
              producibility_decided_at = NOW(),
              updated_at = NOW()
        WHERE id = $4`,
      [input.privilegeType ?? null, input.privilegeBasis ?? null, staffId, documentId],
    );
    return { needsClientPosition: false, freshlyAssignedExhibit: false, exhibitNumber: null, exhibitOrdinal: null };
  }

  // unreviewed: clear both groups.
  await conn.query(
    `UPDATE documents
        SET producibility = 'unreviewed',
            privilege_type = NULL,
            privilege_basis = NULL,
            exhibit_number = NULL,
            exhibit_ordinal = NULL,
            exhibit_assigned_at = NULL,
            exhibit_file_ref = NULL,
            producibility_decided_by = $1,
            producibility_decided_at = NOW(),
            updated_at = NOW()
      WHERE id = $2`,
    [staffId, documentId],
  );
  return { needsClientPosition: false, freshlyAssignedExhibit: false, exhibitNumber: null, exhibitOrdinal: null };
}
