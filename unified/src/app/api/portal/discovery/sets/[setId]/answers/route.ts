import { NextRequest, NextResponse, after } from "next/server";
import { eq } from "drizzle-orm";
import { db } from "@/db";
import { pool } from "@/lib/db";
import { discoveryQuestions, discoverySets } from "@/db/schema";
import { getAuthedClient } from "@/lib/discovery/rfp-portal-auth";
import {
  CLIENT_EDITABLE_STATUSES,
  loadDiscoverySetForClient,
} from "@/lib/discovery/set-portal-auth";
import { validateAnswer } from "@/lib/discovery/validate-answer";
import { saveClientAnswer, writeValidationIfCurrent } from "@/lib/discovery/answer-save";

/**
 * POST /api/portal/discovery/sets/[setId]/answers   { questionId, answer, answerFiles? }
 * Portal client session. Also the target of the portal's pagehide sendBeacon
 * (JSON Blob, same body), so the response must never matter to the caller.
 *
 * Unchanged text writes nothing (no history row). A real change saves, writes a
 * history row and clears validation_*; then the answer is checked AFTER the
 * response (after()), so saving never waits on the model, and the result is
 * written only if the question still holds the text that was checked. The client
 * polls the set GET for the result. Never blocks saving or moving on.
 * `?validate=true` is accepted and ignored (every real save is checked now).
 */
export async function POST(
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
  const set = await loadDiscoverySetForClient(authed.ctx.contactId, setId);
  if (!set) return NextResponse.json({ error: "Not found" }, { status: 404 });

  if (!CLIENT_EDITABLE_STATUSES.includes(set.status)) {
    return NextResponse.json(
      { error: "This questionnaire is no longer editable" },
      { status: 400 },
    );
  }

  const body = (await request.json().catch(() => null)) as
    | { questionId?: unknown; answer?: unknown; answerFiles?: unknown }
    | null;
  const questionId = typeof body?.questionId === "string" ? body.questionId : "";
  const answer = typeof body?.answer === "string" ? body.answer : null;
  if (!questionId || answer === null) {
    return NextResponse.json({ error: "questionId and answer are required" }, { status: 400 });
  }

  const client = await pool.connect();
  let outcome;
  try {
    await client.query("BEGIN");
    outcome = await saveClientAnswer(client, {
      questionId,
      setId,
      answer,
      answerFiles: body?.answerFiles,
      savedBy: authed.ctx.userEmail,
    });
    await client.query("COMMIT");
  } catch (err) {
    await client.query("ROLLBACK").catch(() => {});
    console.error("[portal discovery answers] save failed", err);
    return NextResponse.json({ error: "Save failed" }, { status: 500 });
  } finally {
    client.release();
  }
  if (!outcome.found) {
    return NextResponse.json({ error: "Question not found" }, { status: 404 });
  }

  if (outcome.changed && set.status === "sent_to_client") {
    await db
      .update(discoverySets)
      .set({ status: "in_progress", updatedAt: new Date() })
      .where(eq(discoverySets.id, setId));
  }

  if (outcome.needsCheck) {
    after(async () => {
      try {
        const [q] = await db
          .select({ originalText: discoveryQuestions.originalText, answerType: discoveryQuestions.answerType })
          .from(discoveryQuestions)
          .where(eq(discoveryQuestions.id, questionId));
        if (!q) return;
        const result = await validateAnswer({
          originalQuestion: q.originalText,
          definitions: set.extractedDefinitions,
          instructions: set.extractedInstructions,
          clientAnswer: answer,
          answerType: q.answerType ?? "text",
        });
        await writeValidationIfCurrent(pool, questionId, answer, result);
      } catch (err) {
        console.error("[portal discovery answers] after() validation failed", err);
      }
    });
  }

  return NextResponse.json({
    success: true,
    changed: outcome.changed,
    validationPending: outcome.needsCheck,
  });
}
