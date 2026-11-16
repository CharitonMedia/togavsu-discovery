/**
 * Client answer save + check-on-save (ROGs/RFP stage 3 items 2-3).
 *
 * saveClientAnswer: the answers route calls it inside a transaction. The row is
 * locked, so the history version (MAX+1) cannot race. Unchanged text (null and
 * "" count as the same) writes nothing: blur, Next, visibilitychange and the
 * pagehide beacon all save, and only a real change may add a history row. A
 * real change also clears validation_* so a stale red box never outlives the
 * text it judged.
 *
 * writeValidationIfCurrent: the after() validation writes back ONLY if the
 * question still holds the exact text that was validated; a slow check of an
 * older answer never lands on a newer one.
 */
import type { PoolClient, Pool } from "pg";
import type { ValidationResult } from "@/lib/discovery/validate-answer";

type Queryable = Pick<PoolClient | Pool, "query">;

export type SaveOutcome =
  | { found: false }
  | { found: true; changed: boolean; needsCheck: boolean };

export async function saveClientAnswer(
  c: Queryable,
  p: { questionId: string; setId: string; answer: string; answerFiles?: unknown; savedBy: string },
): Promise<SaveOutcome> {
  const { rows } = await c.query(
    `SELECT client_answer, client_answer_files, validation_status
       FROM discovery_questions WHERE id = $1 AND discovery_set_id = $2 FOR UPDATE`,
    [p.questionId, p.setId],
  );
  const prev = rows[0] as
    | { client_answer: string | null; client_answer_files: unknown; validation_status: string | null }
    | undefined;
  if (!prev) return { found: false };

  const filesChanged =
    p.answerFiles !== undefined &&
    JSON.stringify(p.answerFiles) !== JSON.stringify(prev.client_answer_files);
  const changed = (prev.client_answer ?? "") !== p.answer || filesChanged;
  const hasText = p.answer.trim().length > 0;

  if (!changed) {
    // Nothing to write. Re-check only if a non-empty answer never got a result
    // (e.g. the process restarted mid-check).
    return { found: true, changed: false, needsCheck: hasText && prev.validation_status == null };
  }

  await c.query(
    `UPDATE discovery_questions
        SET client_answer = $2,
            client_answer_files = COALESCE($3::jsonb, client_answer_files),
            answer_state = 'draft',
            validation_status = NULL, validation_message = NULL, validation_details = NULL,
            updated_at = now()
      WHERE id = $1`,
    [p.questionId, p.answer, p.answerFiles === undefined ? null : JSON.stringify(p.answerFiles)],
  );
  await c.query(
    `INSERT INTO discovery_answer_history (question_id, version_number, answer_text, answer_files, saved_by)
     SELECT $1, COALESCE(MAX(h.version_number), 0) + 1, $2,
            (SELECT client_answer_files FROM discovery_questions WHERE id = $1), $3
       FROM discovery_answer_history h WHERE h.question_id = $1`,
    [p.questionId, p.answer, p.savedBy],
  );
  return { found: true, changed: true, needsCheck: hasText };
}

/** Returns true when the result landed (the question still holds `validatedText`). */
export async function writeValidationIfCurrent(
  c: Queryable,
  questionId: string,
  validatedText: string,
  v: ValidationResult,
): Promise<boolean> {
  const res = await c.query(
    `UPDATE discovery_questions
        SET validation_status = $3, validation_message = $4, validation_details = $5::jsonb, updated_at = now()
      WHERE id = $1 AND client_answer = $2`,
    [questionId, validatedText, v.status, v.message, JSON.stringify(v.details)],
  );
  if (!res.rowCount) return false;
  // Stamp the matching history version too, so Stage 4's history shows the check.
  await c.query(
    `UPDATE discovery_answer_history SET validation_status = $3, validation_message = $4
      WHERE id = (SELECT id FROM discovery_answer_history
                   WHERE question_id = $1 AND answer_text = $2
                   ORDER BY version_number DESC LIMIT 1)`,
    [questionId, validatedText, v.status, v.message],
  );
  return true;
}
