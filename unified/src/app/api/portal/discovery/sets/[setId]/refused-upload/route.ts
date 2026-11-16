import { NextRequest, NextResponse } from "next/server";
import { and, eq } from "drizzle-orm";
import { db } from "@/db";
import { discoveryQuestions } from "@/db/schema";
import { getAuthedClient } from "@/lib/discovery/rfp-portal-auth";
import { loadDiscoverySetForClient } from "@/lib/discovery/set-portal-auth";
import { notifyUploadRefused } from "@/lib/discovery/notify-staff";
import { rateLimitAsync } from "@/lib/rate-limit";

const UUID_RE = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

/**
 * POST /api/portal/discovery/sets/[setId]/refused-upload  { questionId, fileName, size }
 * The portal refused a file over 100 MB before uploading it; email Patrick and
 * Erin (getRecipients) so someone calls the client. Nothing is stored.
 * Portal client session.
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

  // Each call sends staff mail; a loop must not become a mail cannon.
  const rl = await rateLimitAsync(`discovery_refused:${authed.ctx.contactId}`, 10, 3_600_000);
  if (!rl.allowed) return NextResponse.json({ error: "Too many requests" }, { status: 429 });

  const { setId } = await params;
  const set = await loadDiscoverySetForClient(authed.ctx.contactId, setId);
  if (!set) return NextResponse.json({ error: "Not found" }, { status: 404 });

  const body = (await request.json().catch(() => null)) as
    | { questionId?: unknown; fileName?: unknown; size?: unknown }
    | null;
  const questionId =
    typeof body?.questionId === "string" && UUID_RE.test(body.questionId) ? body.questionId : "";
  const fileName = typeof body?.fileName === "string" ? body.fileName.slice(0, 255) : "";
  const size = Number(body?.size);
  if (!questionId || !fileName || !Number.isFinite(size) || size < 0) {
    return NextResponse.json({ error: "questionId, fileName and size are required" }, { status: 400 });
  }

  const [question] = await db
    .select({ questionNumber: discoveryQuestions.questionNumber })
    .from(discoveryQuestions)
    .where(and(eq(discoveryQuestions.id, questionId), eq(discoveryQuestions.discoverySetId, setId)));
  if (!question) return NextResponse.json({ error: "Question not found" }, { status: 404 });

  await notifyUploadRefused({
    contactId: authed.ctx.contactId,
    matterId: set.matterId,
    setId,
    questionNumber: question.questionNumber,
    fileName,
    size,
  });
  return NextResponse.json({ success: true });
}
