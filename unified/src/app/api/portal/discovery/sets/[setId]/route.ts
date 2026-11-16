import { NextRequest, NextResponse } from "next/server";
import { asc, eq } from "drizzle-orm";
import { db } from "@/db";
import { discoveryQuestions, discoverySupplements } from "@/db/schema";
import { getAuthedClient } from "@/lib/discovery/rfp-portal-auth";
import { questionLabel } from "@/lib/discovery-set-type";
import { loadDiscoverySetForClient, clientSetShape } from "@/lib/discovery/set-portal-auth";

/**
 * GET /api/portal/discovery/sets/[setId]
 * Set info + all questions for the client answer flow.
 * CRITICAL: strips ALL objection fields — the client never sees attorney
 * strategy. Ownership resolved internally via the set's matter.
 */
export async function GET(
  _request: NextRequest,
  { params }: { params: Promise<{ setId: string }> },
) {
  const authed = await getAuthedClient();
  if (!authed.ok) {
    return NextResponse.json(
      { error: authed.status === 401 ? "Unauthorized" : "Forbidden" },
      { status: authed.status },
    );
  }

  const { setId } = await params;
  const set = await loadDiscoverySetForClient(authed.ctx.contactId, setId);
  if (!set) return NextResponse.json({ error: "Not found" }, { status: 404 });

  const questions = await db
    .select()
    .from(discoveryQuestions)
    .where(eq(discoveryQuestions.discoverySetId, setId))
    .orderBy(asc(discoveryQuestions.sortOrder), asc(discoveryQuestions.questionNumber));

  // The client's own supplements (Rule 56.01(e)); never the firm's review fields.
  const supplements = await db
    .select({
      id: discoverySupplements.id,
      questionId: discoverySupplements.questionId,
      text: discoverySupplements.text,
      files: discoverySupplements.files,
      createdAt: discoverySupplements.createdAt,
    })
    .from(discoverySupplements)
    .where(eq(discoverySupplements.discoverySetId, setId))
    .orderBy(asc(discoverySupplements.createdAt));

  // CRITICAL: strip all objection and attorney-only fields.
  const clientQuestions = questions.map((q) => ({
    id: q.id,
    questionNumber: q.questionNumber,
    label: questionLabel(q.questionNumber, q.questionType),
    text: q.simplifiedText || q.originalText,
    answerType: q.answerType,
    validationHint: q.validationHint,
    clientAnswer: q.clientAnswer,
    clientAnswerFiles: q.clientAnswerFiles,
    answerState: q.answerState,
    validationStatus: q.validationStatus,
    validationMessage: q.validationMessage,
    // what_is_missing is the one "Missing: ..." line shown under the red box.
    validationDetails: q.validationDetails,
    sortOrder: q.sortOrder,
    supplements: supplements
      .filter((s) => s.questionId === q.id)
      .map((s) => ({ id: s.id, text: s.text, files: s.files, createdAt: s.createdAt })),
  }));

  return NextResponse.json({ set: clientSetShape(set), questions: clientQuestions });
}
