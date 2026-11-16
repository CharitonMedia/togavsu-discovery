import { NextRequest, NextResponse } from "next/server";
import { pool } from "@/lib/db";
import { requireDiscoveryApi } from "@/lib/discovery/api-auth";
import { loadQuestionInSet } from "@/lib/discovery/firm-review";
import { CLAIM_COLS, claimRow, parseClaim } from "@/lib/discovery/privilege-log";

type Params = { params: Promise<{ id: string; setId: string; qid: string }> };

/**
 * GET  .../questions/[qid]/privilege -> { claims: [...] }
 * POST .../questions/[qid]/privilege
 *   { privType, basis, description, withheldDate?: "YYYY-MM-DD", author?, recipients? }
 * Missouri Rule 56.01(b)(6): the claim is made expressly and the description says
 * enough about what is withheld to assess the claim without revealing it.
 */
export async function GET(_request: NextRequest, { params }: Params) {
  const gate = await requireDiscoveryApi();
  if ("response" in gate) return gate.response;
  const { id: matterId, setId, qid } = await params;
  if (!(await loadQuestionInSet(pool, { matterId, setId, questionId: qid }))) {
    return NextResponse.json({ error: "Question not found" }, { status: 404 });
  }
  const { rows } = await pool.query(
    `SELECT ${CLAIM_COLS} FROM discovery_privilege_claims WHERE question_id = $1 ORDER BY created_at`,
    [qid],
  );
  return NextResponse.json({ claims: rows.map(claimRow) });
}

export async function POST(request: NextRequest, { params }: Params) {
  const gate = await requireDiscoveryApi();
  if ("response" in gate) return gate.response;
  const { id: matterId, setId, qid } = await params;
  if (!(await loadQuestionInSet(pool, { matterId, setId, questionId: qid }))) {
    return NextResponse.json({ error: "Question not found" }, { status: 404 });
  }
  const claim = parseClaim(await request.json().catch(() => null));
  if (typeof claim === "string") return NextResponse.json({ error: claim }, { status: 400 });
  if (!claim.privType || !claim.basis || !claim.description) {
    return NextResponse.json({ error: "privType, basis and description are required" }, { status: 400 });
  }
  const { rows } = await pool.query(
    `INSERT INTO discovery_privilege_claims
       (question_id, discovery_set_id, priv_type, basis, withheld_date, author, recipients, description, created_by)
     VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9) RETURNING ${CLAIM_COLS}`,
    [qid, setId, claim.privType, claim.basis, claim.withheldDate, claim.author, claim.recipients, claim.description, gate.actorLabel],
  );
  return NextResponse.json({ claim: claimRow(rows[0]) });
}
