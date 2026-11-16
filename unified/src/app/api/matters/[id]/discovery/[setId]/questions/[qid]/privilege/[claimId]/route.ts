import { NextRequest, NextResponse } from "next/server";
import { pool } from "@/lib/db";
import { requireDiscoveryApi } from "@/lib/discovery/api-auth";
import { isUuid, loadQuestionInSet } from "@/lib/discovery/firm-review";
import { CLAIM_COLS, claimRow, parseClaim } from "@/lib/discovery/privilege-log";

type Params = { params: Promise<{ id: string; setId: string; qid: string; claimId: string }> };

const FIELDS: Record<string, string> = {
  privType: "priv_type",
  basis: "basis",
  withheldDate: "withheld_date",
  author: "author",
  recipients: "recipients",
  description: "description",
};
const REQUIRED = ["privType", "basis", "description"];

/**
 * PATCH  .../questions/[qid]/privilege/[claimId]  any subset of the POST fields
 *   (privType, basis, description cannot be blanked) -> { claim }
 * DELETE .../questions/[qid]/privilege/[claimId] -> { success }
 */
export async function PATCH(request: NextRequest, { params }: Params) {
  const gate = await requireDiscoveryApi();
  if ("response" in gate) return gate.response;
  const { id: matterId, setId, qid, claimId } = await params;
  if (!isUuid(claimId) || !(await loadQuestionInSet(pool, { matterId, setId, questionId: qid }))) {
    return NextResponse.json({ error: "Claim not found" }, { status: 404 });
  }
  const body = (await request.json().catch(() => null)) as Record<string, unknown> | null;
  const claim = parseClaim(body);
  if (typeof claim === "string") return NextResponse.json({ error: claim }, { status: 400 });

  const sets: string[] = [];
  const vals: unknown[] = [claimId, qid];
  for (const [key, col] of Object.entries(FIELDS)) {
    if (!(key in (body ?? {}))) continue;
    const v = claim[key as keyof typeof claim];
    if (REQUIRED.includes(key) && !v) {
      return NextResponse.json({ error: `${key} cannot be blank` }, { status: 400 });
    }
    vals.push(v);
    sets.push(`${col} = $${vals.length}`);
  }
  if (sets.length === 0) return NextResponse.json({ error: "No fields to update" }, { status: 400 });

  const { rows } = await pool.query(
    `UPDATE discovery_privilege_claims SET ${sets.join(", ")}
      WHERE id = $1 AND question_id = $2 RETURNING ${CLAIM_COLS}`,
    vals,
  );
  if (!rows[0]) return NextResponse.json({ error: "Claim not found" }, { status: 404 });
  return NextResponse.json({ claim: claimRow(rows[0]) });
}

export async function DELETE(_request: NextRequest, { params }: Params) {
  const gate = await requireDiscoveryApi();
  if ("response" in gate) return gate.response;
  const { id: matterId, setId, qid, claimId } = await params;
  if (!isUuid(claimId) || !(await loadQuestionInSet(pool, { matterId, setId, questionId: qid }))) {
    return NextResponse.json({ error: "Claim not found" }, { status: 404 });
  }
  const { rowCount } = await pool.query(
    `DELETE FROM discovery_privilege_claims WHERE id = $1 AND question_id = $2`,
    [claimId, qid],
  );
  if (!rowCount) return NextResponse.json({ error: "Claim not found" }, { status: 404 });
  return NextResponse.json({ success: true });
}
