/**
 * Stage 4 firm review (PRD-rogs-rfp-discovery.md section 7): the firm's answer
 * (versioned, never touching client_answer or discovery_answer_history), the
 * "Firm review done" / "Attorney approved" transitions, and the party label used
 * to render library objections. Raw SQL on a Queryable so tests run inside a
 * rolled-back transaction.
 */
import type { Pool, PoolClient } from "pg";

type Queryable = Pick<Pool | PoolClient, "query">;

export type FirmAnswer = { text: string; version: number; editedBy: string; editedAt: Date };

/** Latest firm version per question (max version wins). */
export async function latestFirmAnswers(
  c: Queryable,
  questionIds: string[],
): Promise<Map<string, FirmAnswer>> {
  const out = new Map<string, FirmAnswer>();
  if (questionIds.length === 0) return out;
  const { rows } = await c.query(
    `SELECT DISTINCT ON (question_id) question_id, version, text, edited_by, edited_at
       FROM discovery_firm_answers
      WHERE question_id = ANY($1::uuid[])
      ORDER BY question_id, version DESC`,
    [questionIds],
  );
  for (const r of rows) {
    out.set(r.question_id, { text: r.text, version: r.version, editedBy: r.edited_by, editedAt: r.edited_at });
  }
  return out;
}

/**
 * Write the firm's answer as a new version (MAX+1). Same text as the latest
 * version writes nothing. A concurrent writer trips UNIQUE(question_id, version);
 * retry picks the next number.
 */
export async function saveFirmAnswer(
  c: Queryable,
  p: { questionId: string; text: string; editedBy: string },
): Promise<{ version: number; changed: boolean }> {
  for (let attempt = 0; ; attempt++) {
    const latest = (await latestFirmAnswers(c, [p.questionId])).get(p.questionId);
    if (latest && latest.text === p.text) return { version: latest.version, changed: false };
    try {
      const { rows } = await c.query(
        `INSERT INTO discovery_firm_answers (question_id, version, text, edited_by)
         VALUES ($1, $2, $3, $4) RETURNING version`,
        [p.questionId, (latest?.version ?? 0) + 1, p.text, p.editedBy],
      );
      return { version: rows[0].version, changed: true };
    } catch (err) {
      if ((err as { code?: string }).code !== "23505" || attempt >= 2) throw err;
    }
  }
}

type Transition =
  | { ok: true; already: boolean; at: Date }
  | { ok: false; status: 404 | 409; error: string };

type SetRow = {
  status: string;
  set_type: string;
  firm_review_done_at: Date | null;
  attorney_approved_at: Date | null;
};

async function loadSet(c: Queryable, matterId: string, setId: string): Promise<SetRow | null> {
  const { rows } = await c.query(
    `SELECT status, set_type, firm_review_done_at, attorney_approved_at
       FROM discovery_sets WHERE id = $1 AND matter_id = $2`,
    [setId, matterId],
  );
  return rows[0] ?? null;
}

/** "Firm review done": only on a submitted questions_to_client set. Idempotent. */
export async function markFirmReviewDone(
  c: Queryable,
  p: { matterId: string; setId: string; actor: string },
): Promise<Transition> {
  const set = await loadSet(c, p.matterId, p.setId);
  if (!set || set.set_type !== "questions_to_client") {
    return { ok: false, status: 404, error: "Discovery set not found" };
  }
  if (set.firm_review_done_at) return { ok: true, already: true, at: set.firm_review_done_at };
  if (set.status !== "submitted") {
    return { ok: false, status: 409, error: `Firm review is done only after the client submits (status is "${set.status}")` };
  }
  const { rows } = await c.query(
    `UPDATE discovery_sets SET firm_review_done_at = now(), firm_review_done_by = $2, updated_at = now()
      WHERE id = $1 AND firm_review_done_at IS NULL RETURNING firm_review_done_at`,
    [p.setId, p.actor],
  );
  return { ok: true, already: rows.length === 0, at: rows[0]?.firm_review_done_at ?? new Date() };
}

/** "Attorney approved": only after firm review done; status -> ready. Role gate is the caller's. */
export async function approveSet(
  c: Queryable,
  p: { matterId: string; setId: string; actor: string },
): Promise<Transition> {
  const set = await loadSet(c, p.matterId, p.setId);
  if (!set || set.set_type !== "questions_to_client") {
    return { ok: false, status: 404, error: "Discovery set not found" };
  }
  if (set.attorney_approved_at) return { ok: true, already: true, at: set.attorney_approved_at };
  if (!set.firm_review_done_at) {
    return { ok: false, status: 409, error: "Attorney approval comes after Firm review done" };
  }
  const { rows } = await c.query(
    `UPDATE discovery_sets
        SET attorney_approved_at = now(), attorney_approved_by = $2, status = 'ready', updated_at = now()
      WHERE id = $1 AND attorney_approved_at IS NULL RETURNING attorney_approved_at`,
    [p.setId, p.actor],
  );
  return { ok: true, already: rows.length === 0, at: rows[0]?.attorney_approved_at ?? new Date() };
}

const POSITION_LABELS: Record<string, string> = {
  petitioner: "Petitioner",
  respondent: "Respondent",
  plaintiff: "Plaintiff",
  defendant: "Defendant",
};

/** {{party}} for library objections: the client's side from matters.client_position. */
export function partyLabel(clientPosition: string | null | undefined): string {
  return (clientPosition && POSITION_LABELS[clientPosition]) || "Responding party";
}

/** {{request_noun}}: "request" for RFP questions, "interrogatory" otherwise. */
export function requestNoun(questionType: string | null | undefined): string {
  return questionType === "rfp" ? "request" : "interrogatory";
}

const UUID_RE = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

/** The question if it belongs to this set on this matter (bad ids = null, no cast errors). */
export async function loadQuestionInSet(
  c: Queryable,
  p: { matterId: string; setId: string; questionId: string },
): Promise<{ id: string; questionType: string | null; setStatus: string } | null> {
  if (![p.matterId, p.setId, p.questionId].every((v) => UUID_RE.test(v))) return null;
  const { rows } = await c.query(
    `SELECT q.id, q.question_type, ds.status
       FROM discovery_questions q JOIN discovery_sets ds ON ds.id = q.discovery_set_id
      WHERE q.id = $1 AND ds.id = $2 AND ds.matter_id = $3`,
    [p.questionId, p.setId, p.matterId],
  );
  const r = rows[0];
  return r ? { id: r.id, questionType: r.question_type, setStatus: r.status } : null;
}

export function isUuid(v: string): boolean {
  return UUID_RE.test(v);
}
