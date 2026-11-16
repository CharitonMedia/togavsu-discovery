import { NextRequest, NextResponse } from "next/server";
import { pool } from "@/lib/db";
import { requireDiscoveryApi } from "@/lib/discovery/api-auth";
import { loadQuestionInSet } from "@/lib/discovery/firm-review";
import { wordDiff } from "@/lib/discovery/word-diff";

type Params = { params: Promise<{ id: string; setId: string; qid: string }> };

/**
 * GET /api/matters/[id]/discovery/[setId]/questions/[qid]/history
 * Every saved version of the client's answer (discovery_answer_history), oldest
 * first, each with `diff`: word-level spans [{op: same|ins|del, text}] against
 * the version before it (null for version 1).
 */
export async function GET(_request: NextRequest, { params }: Params) {
  const gate = await requireDiscoveryApi();
  if ("response" in gate) return gate.response;
  const { id: matterId, setId, qid } = await params;

  if (!(await loadQuestionInSet(pool, { matterId, setId, questionId: qid }))) {
    return NextResponse.json({ error: "Question not found" }, { status: 404 });
  }

  const { rows } = await pool.query(
    `SELECT id, version_number, answer_text, answer_files, validation_status, validation_message,
            saved_at, saved_by
       FROM discovery_answer_history WHERE question_id = $1
      ORDER BY version_number, saved_at`,
    [qid],
  );
  const history = rows.map((r, i) => ({
    id: r.id,
    versionNumber: r.version_number,
    answerText: r.answer_text,
    answerFiles: r.answer_files,
    validationStatus: r.validation_status,
    validationMessage: r.validation_message,
    savedAt: r.saved_at.toISOString(),
    savedBy: r.saved_by,
    diff: i === 0 ? null : wordDiff(rows[i - 1].answer_text ?? "", r.answer_text ?? ""),
  }));
  return NextResponse.json({ history });
}
