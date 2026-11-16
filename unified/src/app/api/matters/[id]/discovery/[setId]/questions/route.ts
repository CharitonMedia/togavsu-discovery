import { requireDiscoveryApi } from "@/lib/discovery/api-auth";
import { NextRequest, NextResponse } from "next/server";
import { db } from "@/lib/db";
import { discoverySets, discoveryQuestions } from "@/lib/schema";
import { and, asc, eq, inArray } from "drizzle-orm";
import { isAdjacentRun, mergeFields, renumber, splitNumbers } from "@/lib/discovery/question-ops";

/**
 * POST /api/matters/[id]/discovery/[setId]/questions
 * Staff split / merge of questions. Only while the set is in staff_review
 * (409 otherwise: answers, history and uploads hang off question rows after share).
 * Either action clears an "Approved for client" stamp.
 *
 * { action: "split", questionId, parts: [{ originalText, simplifiedText? }, ...] }   (2+ parts)
 *   The question keeps its id as part 1; parts 2..N are new rows copying its type,
 *   answer type and objection flags. Numbers become 5a, 5b, ...
 * { action: "merge", questionIds: [...] }   (2+, adjacent in sort order)
 *   The first question survives with joined text; the rest are deleted. Number "5–7".
 *
 * sort_order is renumbered 1..n for the whole set. Returns { success, questionIds, approvalCleared }.
 */

class HttpError extends Error {
  constructor(public status: number, message: string) {
    super(message);
  }
}

type Part = { originalText: string; simplifiedText?: string | null };

export async function POST(
  request: NextRequest,
  { params }: { params: Promise<{ id: string; setId: string }> },
) {
  const gate = await requireDiscoveryApi();
  if ("response" in gate) return gate.response;

  const { id: matterId, setId } = await params;

  let body: { action?: string; questionId?: string; parts?: Part[]; questionIds?: string[] };
  try {
    body = await request.json();
  } catch {
    return NextResponse.json({ error: "Invalid JSON body" }, { status: 400 });
  }

  if (body.action === "split") {
    const parts = body.parts;
    if (
      typeof body.questionId !== "string" ||
      !Array.isArray(parts) ||
      parts.length < 2 ||
      parts.some((p) => typeof p?.originalText !== "string" || !p.originalText.trim())
    ) {
      return NextResponse.json(
        { error: "split needs questionId and 2+ parts, each with non-empty originalText" },
        { status: 400 },
      );
    }
  } else if (body.action === "merge") {
    if (!Array.isArray(body.questionIds) || body.questionIds.length < 2 || body.questionIds.some((x) => typeof x !== "string")) {
      return NextResponse.json({ error: "merge needs questionIds (2+)" }, { status: 400 });
    }
  } else {
    return NextResponse.json({ error: 'action must be "split" or "merge"' }, { status: 400 });
  }

  try {
    const result = await db.transaction(async (tx) => {
      const [set] = await tx
        .select({
          id: discoverySets.id,
          matterId: discoverySets.matterId,
          status: discoverySets.status,
          approvedForClientAt: discoverySets.approvedForClientAt,
        })
        .from(discoverySets)
        .where(eq(discoverySets.id, setId))
        .for("update");
      if (!set || set.matterId !== matterId) throw new HttpError(404, "Discovery set not found");
      if (set.status !== "staff_review") {
        throw new HttpError(409, `Split and merge are only allowed in staff review (status is "${set.status}")`);
      }

      const rows = await tx
        .select()
        .from(discoveryQuestions)
        .where(eq(discoveryQuestions.discoverySetId, setId))
        .orderBy(asc(discoveryQuestions.sortOrder), asc(discoveryQuestions.createdAt));
      let order = rows.map((r) => r.id);
      const now = new Date();
      let questionIds: string[];

      if (body.action === "split") {
        const q = rows.find((r) => r.id === body.questionId);
        if (!q) throw new HttpError(404, "Question not found in this set");
        const parts = body.parts!;
        const numbers = splitNumbers(q.questionNumber, parts.length);
        const clean = (s: string | null | undefined) => (s && s.trim() ? s.trim() : null);

        await tx
          .update(discoveryQuestions)
          .set({
            questionNumber: numbers[0],
            originalText: parts[0].originalText.trim(),
            simplifiedText: clean(parts[0].simplifiedText),
            updatedAt: now,
          })
          .where(eq(discoveryQuestions.id, q.id));

        const inserted = await tx
          .insert(discoveryQuestions)
          .values(
            parts.slice(1).map((p, i) => ({
              discoverySetId: setId,
              questionNumber: numbers[i + 1],
              originalText: p.originalText.trim(),
              simplifiedText: clean(p.simplifiedText),
              questionType: q.questionType,
              answerType: q.answerType,
              isObjectionable: q.isObjectionable,
              objectionGrounds: q.objectionGrounds,
              objectionText: q.objectionText,
              objectionNote: q.objectionNote,
              sortOrder: q.sortOrder,
            })),
          )
          .returning({ id: discoveryQuestions.id });

        questionIds = [q.id, ...inserted.map((r) => r.id)];
        const at = order.indexOf(q.id);
        order = [...order.slice(0, at), ...questionIds, ...order.slice(at + 1)];
      } else {
        const ids = body.questionIds!;
        if (!isAdjacentRun(order, ids)) {
          throw new HttpError(400, "Merge needs 2+ questions from this set that sit next to each other");
        }
        const run = rows.filter((r) => ids.includes(r.id));
        const [keep, ...drop] = run;
        await tx
          .update(discoveryQuestions)
          .set({ ...mergeFields(run), updatedAt: now })
          .where(eq(discoveryQuestions.id, keep.id));
        await tx.delete(discoveryQuestions).where(
          and(
            eq(discoveryQuestions.discoverySetId, setId),
            inArray(discoveryQuestions.id, drop.map((r) => r.id)),
          ),
        );
        questionIds = [keep.id];
        order = order.filter((id) => !drop.some((r) => r.id === id));
      }

      for (const { id, sortOrder } of renumber(order)) {
        await tx.update(discoveryQuestions).set({ sortOrder }).where(eq(discoveryQuestions.id, id));
      }

      await tx
        .update(discoverySets)
        .set({ approvedForClientAt: null, approvedForClientBy: null, updatedAt: now })
        .where(eq(discoverySets.id, setId));

      return { questionIds, approvalCleared: !!set.approvedForClientAt };
    });

    return NextResponse.json({ success: true, ...result });
  } catch (err) {
    if (err instanceof HttpError) return NextResponse.json({ error: err.message }, { status: err.status });
    throw err;
  }
}
