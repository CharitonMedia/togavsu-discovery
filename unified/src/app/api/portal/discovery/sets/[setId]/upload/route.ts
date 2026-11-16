/**
 * POST /api/portal/discovery/sets/[setId]/upload?questionId=&filename=[&description=][&supplement=1]
 *
 * A supporting document for one discovery question. STREAMED (ROGs/RFP stage 3):
 * the request body IS the file, metadata rides in the query string, and the path
 * is excluded from the middleware matcher so Next's 30 MiB body buffer does not
 * truncate it (src/middleware.ts). Same pattern as
 * api/portal/matters/[matterId]/documents/stream: streamToFile to the matter's
 * canonical folder, type decided by the first bytes (classifyClientUpload), the
 * per-matter 24h quota, then persistStreamedClientUpload (documents rows).
 *
 * Answer mode (default): set must be client-editable; the document is appended
 * to the question's client_answer_files and a history row is written.
 * Supplement mode (supplement=1): set must be submitted or ready AND response served; the
 * document is only filed, and the client then lists its documentId when it
 * POSTs .../supplements (which ties it to the supplement's files).
 *
 * Over MAX_PORTAL_DISCOVERY_FILE_BYTES (100 MiB) -> 413 with the office message,
 * and Patrick and Erin are emailed (the client normally refuses it before upload
 * and calls .../upload-refused itself; this is the server-side backstop).
 */
import { NextRequest, NextResponse } from "next/server";
import { unlink } from "node:fs/promises";
import { and, eq, sql } from "drizzle-orm";
import { db } from "@/db";
import { discoveryAnswerHistory, discoveryQuestions, discoverySets, matters } from "@/db/schema";
import { getAuthedClient } from "@/lib/discovery/rfp-portal-auth";
import {
  CLIENT_EDITABLE_STATUSES,
  loadDiscoverySetForClient,
  canSupplement,
} from "@/lib/discovery/set-portal-auth";
import { rateLimitAsync, RATE_LIMITS } from "@/lib/rate-limit";
import { streamToFile, UploadTooLargeError } from "@/lib/documents/stream-upload";
import { sanitizeFilename } from "@/lib/uploads/validate-upload";
import { reserveClientUploadPath } from "@/lib/portal/storage";
import { persistStreamedClientUpload } from "@/lib/portal/persist-streamed-upload";
import { classifyClientUpload, readHead, CLIENT_UPLOAD_TYPE_ERROR } from "@/lib/portal/client-upload-type";
import { notifyUploadRefused } from "@/lib/discovery/notify-staff";
import {
  MAX_PORTAL_DISCOVERY_FILE_BYTES,
  MAX_MATTER_DAILY_BYTES,
  MAX_MATTER_DAILY_FILES,
  DISCOVERY_FILE_TOO_LARGE_MESSAGE,
} from "@/lib/upload-limits";

export const runtime = "nodejs";
export const dynamic = "force-dynamic";

const DAILY_LIMIT_MESSAGE =
  "That's as much as this portal accepts in a day. Call the office and we'll take the rest another way.";
const UUID_RE = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

function fail(error: string, status: number): NextResponse {
  return NextResponse.json({ error }, { status, headers: { "Cache-Control": "no-store" } });
}

export async function POST(
  request: NextRequest,
  { params }: { params: Promise<{ setId: string }> },
) {
  const authed = await getAuthedClient();
  if (!authed.ok) return fail(authed.status === 401 ? "Unauthorized" : "Forbidden", authed.status);
  const { contactId, userEmail } = authed.ctx;

  const rl = await rateLimitAsync(
    `portal_upload:${contactId}`,
    RATE_LIMITS.portalUpload.limit,
    RATE_LIMITS.portalUpload.windowMs,
  );
  if (!rl.allowed) {
    return fail("That's a lot of uploads at once. Give it a few minutes and try again.", 429);
  }

  const { setId } = await params;
  if (!UUID_RE.test(setId)) return fail("Not found", 404);
  const set = await loadDiscoverySetForClient(contactId, setId);
  if (!set) return fail("Not found", 404);

  const q = request.nextUrl.searchParams;
  const supplement = q.get("supplement") === "1";
  if (supplement ? !canSupplement(set) : !CLIENT_EDITABLE_STATUSES.includes(set.status)) {
    return fail(
      supplement ? "Supplements open after your answers are served." : "This questionnaire is no longer editable",
      400,
    );
  }

  const questionId = q.get("questionId") || "";
  if (!UUID_RE.test(questionId)) return fail("questionId is required", 400);
  const description = q.get("description")?.trim() || null;
  const requestedName = sanitizeFilename(q.get("filename") || "upload");
  if (!request.body) return fail("No file was received.", 400);

  const [question] = await db
    .select()
    .from(discoveryQuestions)
    .where(and(eq(discoveryQuestions.id, questionId), eq(discoveryQuestions.discoverySetId, setId)));
  if (!question) return fail("Question not found", 404);

  const refuse = async (size: number) => {
    await notifyUploadRefused({
      contactId,
      matterId: set.matterId,
      setId,
      questionNumber: question.questionNumber,
      fileName: requestedName,
      size,
    });
    return fail(DISCOVERY_FILE_TOO_LARGE_MESSAGE, 413);
  };

  // Content-Length is advisory (a client can lie); streamToFile's limit is the gate.
  const declared = Number(request.headers.get("content-length") ?? 0);
  if (declared > MAX_PORTAL_DISCOVERY_FILE_BYTES) return refuse(declared); // UPLOAD-LIMIT-MARKER

  // Per-matter rolling-24h volume, shared with the portal documents route.
  const [matter] = await db
    .select({ internalNumber: matters.internalNumber })
    .from(matters)
    .where(eq(matters.id, set.matterId));
  if (!matter?.internalNumber) return fail("Matter folder unavailable", 500);
  const { rows } = await db.execute(
    sql`SELECT count(*)::int AS n, COALESCE(sum(file_size), 0)::bigint AS bytes
        FROM documents
        WHERE matter_id = ${set.matterId} AND source = 'client_upload'
          AND created_at > now() - interval '24 hours'`,
  );
  const usage = (rows as unknown as Array<{ n: number; bytes: string | number }>)[0];
  const remainingBytes = MAX_MATTER_DAILY_BYTES - Number(usage?.bytes ?? 0);
  if (Number(usage?.n ?? 0) >= MAX_MATTER_DAILY_FILES || remainingBytes <= 0) {
    return fail(DAILY_LIMIT_MESSAGE, 413);
  }
  const limit = Math.min(MAX_PORTAL_DISCOVERY_FILE_BYTES, remainingBytes); // UPLOAD-LIMIT-MARKER

  const reserved = await reserveClientUploadPath({
    matterNumber: matter.internalNumber,
    originalFileName: requestedName,
  });

  let streamed: { size: number; sha256: string };
  try {
    streamed = await streamToFile(request.body, reserved.absolutePath, limit);
  } catch (err) {
    // streamToFile already unlinked the partial file.
    if (err instanceof UploadTooLargeError) {
      return limit < MAX_PORTAL_DISCOVERY_FILE_BYTES ? fail(DAILY_LIMIT_MESSAGE, 413) : refuse(declared || limit + 1);
    }
    console.error("[portal discovery upload] stream", err);
    return fail("That upload didn't finish. Please try it again.", 500);
  }
  if (streamed.size === 0) {
    await unlink(reserved.absolutePath).catch(() => {});
    return fail("That file was empty.", 400);
  }

  const classified = classifyClientUpload(await readHead(reserved.absolutePath), requestedName);
  if (!classified) {
    await unlink(reserved.absolutePath).catch(() => {});
    return fail(CLIENT_UPLOAD_TYPE_ERROR, 400);
  }

  let persisted: { visibleDocumentId: string };
  try {
    persisted = await persistStreamedClientUpload({
      matterId: set.matterId,
      uploadedByContactId: contactId,
      absolutePath: reserved.absolutePath,
      originalFileName: classified.storedName,
      mimeType: classified.mimeType,
      fileSize: streamed.size,
      contentHash: streamed.sha256,
      recordFileType: true,
    });
  } catch (err) {
    await unlink(reserved.absolutePath).catch(() => {});
    console.error("[portal discovery upload] persist", err);
    return fail("We couldn't save that file. Please try it again.", 500);
  }

  const entry = { documentId: persisted.visibleDocumentId, fileName: classified.storedName, description };

  if (!supplement) {
    const updatedFiles = [
      ...((question.clientAnswerFiles as Array<Record<string, unknown>>) || []),
      entry,
    ];
    await db
      .update(discoveryQuestions)
      // a file is an answer: same state the text save sets
      .set({ clientAnswerFiles: updatedFiles, answerState: "draft", updatedAt: new Date() })
      .where(eq(discoveryQuestions.id, questionId));

    const [{ count } = { count: 0 }] = await db
      .select({ count: sql<number>`count(*)::int` })
      .from(discoveryAnswerHistory)
      .where(eq(discoveryAnswerHistory.questionId, questionId));
    await db.insert(discoveryAnswerHistory).values({
      questionId,
      versionNumber: count + 1,
      answerText: question.clientAnswer,
      answerFiles: updatedFiles,
      savedBy: userEmail,
    });

    if (set.status === "sent_to_client") {
      await db
        .update(discoverySets)
        .set({ status: "in_progress", updatedAt: new Date() })
        .where(eq(discoverySets.id, setId));
    }
  }

  return NextResponse.json({ success: true, ...entry, fileSize: streamed.size });
}
