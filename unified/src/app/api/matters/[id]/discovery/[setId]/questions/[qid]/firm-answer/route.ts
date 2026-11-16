import { NextRequest, NextResponse } from "next/server";
import { pool } from "@/lib/db";
import { requireDiscoveryApi } from "@/lib/discovery/api-auth";
import { loadQuestionInSet, saveFirmAnswer } from "@/lib/discovery/firm-review";

type Params = { params: Promise<{ id: string; setId: string; qid: string }> };

/**
 * GET  .../questions/[qid]/firm-answer  -> { versions: [{version,text,editedBy,editedAt}] } newest first
 * POST .../questions/[qid]/firm-answer  { text } -> { version, changed }
 * The firm's answer, separate from the client's: each save is a new version in
 * discovery_firm_answers (same text as the latest = no new version). Never
 * touches client_answer or discovery_answer_history.
 */
export async function GET(_request: NextRequest, { params }: Params) {
  const gate = await requireDiscoveryApi();
  if ("response" in gate) return gate.response;
  const { id: matterId, setId, qid } = await params;
  if (!(await loadQuestionInSet(pool, { matterId, setId, questionId: qid }))) {
    return NextResponse.json({ error: "Question not found" }, { status: 404 });
  }
  const { rows } = await pool.query(
    `SELECT version, text, edited_by, edited_at FROM discovery_firm_answers
      WHERE question_id = $1 ORDER BY version DESC`,
    [qid],
  );
  return NextResponse.json({
    versions: rows.map((r) => ({
      version: r.version,
      text: r.text,
      editedBy: r.edited_by,
      editedAt: r.edited_at.toISOString(),
    })),
  });
}

export async function POST(request: NextRequest, { params }: Params) {
  const gate = await requireDiscoveryApi();
  if ("response" in gate) return gate.response;
  const { id: matterId, setId, qid } = await params;
  if (!(await loadQuestionInSet(pool, { matterId, setId, questionId: qid }))) {
    return NextResponse.json({ error: "Question not found" }, { status: 404 });
  }
  const body = (await request.json().catch(() => null)) as { text?: unknown } | null;
  if (typeof body?.text !== "string" || !body.text.trim()) {
    return NextResponse.json({ error: "text is required" }, { status: 400 });
  }
  const result = await saveFirmAnswer(pool, { questionId: qid, text: body.text, editedBy: gate.actorLabel });
  return NextResponse.json(result);
}
