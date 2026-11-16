import { NextRequest, NextResponse } from "next/server";
import { and, desc, eq } from "drizzle-orm";
import { db } from "@/db";
import { discoveryAnswerHistory, discoveryQuestions } from "@/db/schema";
import { getAuthedClient } from "@/lib/discovery/rfp-portal-auth";
import { loadDiscoverySetForClient } from "@/lib/discovery/set-portal-auth";

/**
 * GET /api/portal/discovery/sets/[setId]/history?questionId=xxx
 * Answer version history for a question on a set the client owns. (Staff
 * review history lives in the staff portal; this portal route is
 * client-only.)
 */
export async function GET(
  request: NextRequest,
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
  const questionId = request.nextUrl.searchParams.get("questionId");
  if (!questionId) {
    return NextResponse.json({ error: "questionId query param is required" }, { status: 400 });
  }

  const set = await loadDiscoverySetForClient(authed.ctx.contactId, setId);
  if (!set) return NextResponse.json({ error: "Not found" }, { status: 404 });

  const [question] = await db
    .select({ id: discoveryQuestions.id })
    .from(discoveryQuestions)
    .where(
      and(
        eq(discoveryQuestions.id, questionId),
        eq(discoveryQuestions.discoverySetId, setId),
      ),
    );

  if (!question) {
    return NextResponse.json({ error: "Question not found" }, { status: 404 });
  }

  const history = await db
    .select()
    .from(discoveryAnswerHistory)
    .where(eq(discoveryAnswerHistory.questionId, questionId))
    .orderBy(desc(discoveryAnswerHistory.versionNumber));

  return NextResponse.json({
    history: history.map((h) => ({
      id: h.id,
      versionNumber: h.versionNumber,
      answerText: h.answerText,
      answerFiles: h.answerFiles,
      validationStatus: h.validationStatus,
      validationMessage: h.validationMessage,
      savedAt: h.savedAt.toISOString(),
      savedBy: h.savedBy,
    })),
  });
}
