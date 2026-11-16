/**
 * The set's privilege log (Missouri Rule 56.01(b)(6)): every privilege claim on
 * the set's questions, in question order. Stage 5 renders it as the exhibit.
 */
import type { Pool, PoolClient } from "pg";
import { pool } from "@/lib/db";

type Queryable = Pick<Pool | PoolClient, "query">;

export type PrivilegeLogRow = {
  id: string;
  questionId: string;
  questionNumber: string;
  questionType: string | null;
  privType: string;
  basis: string;
  withheldDate: string | null; // YYYY-MM-DD
  author: string | null;
  recipients: string | null;
  description: string;
  createdBy: string;
  createdAt: Date;
};

export async function getPrivilegeLog(setId: string, c: Queryable = pool): Promise<PrivilegeLogRow[]> {
  const { rows } = await c.query(
    `SELECT p.id, p.question_id, q.question_number, q.question_type, p.priv_type, p.basis,
            to_char(p.withheld_date, 'YYYY-MM-DD') AS withheld_date, p.author, p.recipients,
            p.description, p.created_by, p.created_at
       FROM discovery_privilege_claims p
       JOIN discovery_questions q ON q.id = p.question_id
      WHERE p.discovery_set_id = $1
      ORDER BY q.sort_order, q.created_at, p.created_at`,
    [setId],
  );
  return rows.map((r) => ({
    id: r.id,
    questionId: r.question_id,
    questionNumber: r.question_number,
    questionType: r.question_type,
    privType: r.priv_type,
    basis: r.basis,
    withheldDate: r.withheld_date,
    author: r.author,
    recipients: r.recipients,
    description: r.description,
    createdBy: r.created_by,
    createdAt: r.created_at,
  }));
}

// ---- claim route helpers (route files may export only handlers) ----

const DATE_RE = /^\d{4}-\d{2}-\d{2}$/;
const str = (v: unknown) => (typeof v === "string" && v.trim() ? v.trim() : null);

export type ClaimInput = {
  privType: string | null;
  basis: string | null;
  withheldDate: string | null;
  author: string | null;
  recipients: string | null;
  description: string | null;
};

/** Parse a claim body; returns an error string when a field is malformed. */
export function parseClaim(body: Record<string, unknown> | null): ClaimInput | string {
  if (!body) return "JSON body required";
  const withheldDate = str(body.withheldDate);
  if (withheldDate && !DATE_RE.test(withheldDate)) return "withheldDate must be YYYY-MM-DD";
  return {
    privType: str(body.privType),
    basis: str(body.basis),
    withheldDate,
    author: str(body.author),
    recipients: str(body.recipients),
    description: str(body.description),
  };
}

export function claimRow(r: Record<string, unknown>) {
  return {
    id: r.id,
    questionId: r.question_id,
    privType: r.priv_type,
    basis: r.basis,
    withheldDate: r.withheld_date,
    author: r.author,
    recipients: r.recipients,
    description: r.description,
    createdBy: r.created_by,
    createdAt: (r.created_at as Date).toISOString(),
  };
}

export const CLAIM_COLS = `id, question_id, priv_type, basis, to_char(withheld_date, 'YYYY-MM-DD') AS withheld_date,
  author, recipients, description, created_by, created_at`;
