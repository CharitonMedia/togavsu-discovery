import { NextRequest, NextResponse } from "next/server";
import { and, eq, inArray } from "drizzle-orm";
import { db } from "@/db";
import { discoveryQuestions, discoverySupplements, documents } from "@/db/schema";
import { getAuthedClient } from "@/lib/discovery/rfp-portal-auth";
import { canSupplement, loadDiscoverySetForClient } from "@/lib/discovery/set-portal-auth";
import { clientAndMatter, emailStaff, staffSetUrl } from "@/lib/discovery/notify-staff";

const UUID_RE = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

/**
 * POST /api/portal/discovery/sets/[setId]/supplements
 *   { questionId, text, documentIds?: string[] }
 * Portal client session. Duty to supplement (Missouri Rule 56.01(e)): only when
 * the set is submitted (or ready, attorney approved) AND staff marked the response served (400 otherwise).
 * Inserts a discovery_supplements row; the original answer is never touched.
 * documentIds are files the client already sent through .../upload?supplement=1;
 * each must be a client upload by this contact on this matter. Emails Patrick
 * and Erin; the matter shows "Client supplement: review" until Stage 4 review.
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
  if (!canSupplement(set)) {
    return NextResponse.json(
      { error: "Supplements open after your answers are submitted and served." },
      { status: 400 },
    );
  }

  const body = (await request.json().catch(() => null)) as
    | { questionId?: unknown; text?: unknown; documentIds?: unknown }
    | null;
  const questionId =
    typeof body?.questionId === "string" && UUID_RE.test(body.questionId) ? body.questionId : "";
  const text = typeof body?.text === "string" ? body.text.trim() : "";
  const documentIds = Array.isArray(body?.documentIds)
    ? [...new Set(body.documentIds.filter((d): d is string => typeof d === "string" && UUID_RE.test(d)))]
    : [];
  if (!questionId || (!text && documentIds.length === 0)) {
    return NextResponse.json({ error: "questionId and a supplement (text or files) are required" }, { status: 400 });
  }

  const [question] = await db
    .select({ id: discoveryQuestions.id, questionNumber: discoveryQuestions.questionNumber })
    .from(discoveryQuestions)
    .where(and(eq(discoveryQuestions.id, questionId), eq(discoveryQuestions.discoverySetId, setId)));
  if (!question) return NextResponse.json({ error: "Question not found" }, { status: 404 });

  let files: Array<{ documentId: string; fileName: string; description: null }> = [];
  if (documentIds.length > 0) {
    const docs = await db
      .select({ id: documents.id, name: documents.originalFileName })
      .from(documents)
      .where(
        and(
          inArray(documents.id, documentIds),
          eq(documents.matterId, set.matterId),
          eq(documents.uploadedByContactId, authed.ctx.contactId),
        ),
      );
    if (docs.length !== documentIds.length) {
      return NextResponse.json({ error: "One of those files is not yours to attach" }, { status: 400 });
    }
    files = docs.map((d) => ({ documentId: d.id, fileName: d.name ?? "file", description: null }));
  }

  const [row] = await db
    .insert(discoverySupplements)
    .values({
      questionId,
      discoverySetId: setId,
      text,
      files,
      createdByClient: authed.ctx.userEmail,
    })
    .returning({
      id: discoverySupplements.id,
      text: discoverySupplements.text,
      files: discoverySupplements.files,
      createdAt: discoverySupplements.createdAt,
    });

  const { clientName, matterNumber } = await clientAndMatter(authed.ctx.contactId, set.matterId);
  await emailStaff(
    set.matterId,
    `${clientName} supplemented a discovery answer, ${matterNumber}`,
    `${clientName} sent a supplemental answer to question ${question.questionNumber}` +
      ` (${set.documentTitle || set.sourceFilename}).\n\n` +
      (files.length ? `Files: ${files.map((f) => f.fileName).join(", ")}\n\n` : "") +
      `Review: ${staffSetUrl(set.matterId, setId)}`,
    "discovery.supplement",
  );

  return NextResponse.json({ success: true, supplement: row });
}
