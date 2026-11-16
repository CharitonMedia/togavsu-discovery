import { NextRequest, NextResponse } from "next/server";
import { and, eq } from "drizzle-orm";
import { db } from "@/db";
import { rfpRequests, rfpSessions } from "@/db/schema";
import {
  getAuthedClient,
  getOrCreateSession,
  loadRfpRequestForClient,
  type InProgressUpload,
} from "@/lib/discovery/rfp-portal-auth";
import {
  addUpload,
  setClientConfirmation,
  setStatus,
  readManifest,
} from "@/lib/discovery/rfp-manifest";
import type {
  AiResponsivenessCheck,
  ManifestUpload,
} from "@/lib/discovery/rfp-types";

/**
 * Map the in-progress session's assessment string into the manifest's enum.
 * "unknown" (or anything unrecognized) maps to null so the manifest stays
 * clean — staff can re-run Tier 1 to get a real verdict.
 */
function mapAssessment(a: string): AiResponsivenessCheck["assessment"] {
  switch (a) {
    case "responsive":
      return "responsive";
    case "partially_responsive":
    case "partially-responsive":
      return "partially_responsive";
    case "non_responsive":
    case "non-responsive":
      return "non_responsive";
    case "scope_flag":
      return "scope_flag";
    default:
      return null;
  }
}

/**
 * POST /api/portal/discovery/rfp/requests/[requestId]/confirm
 * - Validates at least one in-progress upload exists.
 * - Writes each upload into manifest.json with disposition='uploaded'.
 * - Records client confirmation + flips status to 'client-confirmed' in
 *   manifest AND in rfp_requests.
 * - Clears the client's session row.
 */
export async function POST(
  request: NextRequest,
  { params }: { params: Promise<{ requestId: string }> },
) {
  const authed = await getAuthedClient();
  if (!authed.ok) {
    return NextResponse.json(
      { error: authed.status === 401 ? "Unauthorized" : "Forbidden" },
      { status: authed.status },
    );
  }
  const { userId, userEmail, contactId } = authed.ctx;
  const { requestId } = await params;

  let body: { additionalDocsNoted?: string | null } = {};
  try {
    body = await request.json();
  } catch {
    body = {};
  }

  try {
    const loaded = await loadRfpRequestForClient(contactId, requestId);
    if (!loaded) return NextResponse.json({ error: "Not found" }, { status: 404 });
    const { request: rfpReq } = loaded;

    if (rfpReq.track !== "rfp_served") {
      return NextResponse.json({ error: "Not found" }, { status: 404 });
    }
    if (rfpReq.status !== "incomplete") {
      return NextResponse.json(
        { error: "This request has already been confirmed." },
        { status: 400 },
      );
    }

    const session = await getOrCreateSession(rfpReq.id, userId);
    const uploads = (session.inProgressUploads as InProgressUpload[] | null) ?? [];
    if (uploads.length === 0) {
      return NextResponse.json(
        { error: "Upload at least one document before confirming." },
        { status: 400 },
      );
    }

    for (const up of uploads) {
      const manifestUpload: ManifestUpload = {
        filename: up.filename,
        uploaded_at: up.uploadedAt,
        uploaded_by: userEmail,
        disposition: "uploaded",
        ai_quality_check: { passed: null, notes: null },
        ai_responsiveness_check: {
          assessment: mapAssessment(up.aiResponsivenessCheck.assessment),
          notes: up.aiResponsivenessCheck.notes,
          checked_at: up.aiResponsivenessCheck.checkedAt,
        },
        privilege_flag: {
          flagged: false,
          basis: null,
          flagged_by: null,
          flagged_at: null,
          notes: null,
          resolved: null,
          resolved_by: null,
          resolved_at: null,
          privilege_log_entry: null,
        },
      };
      await addUpload(rfpReq.storagePath, manifestUpload);
    }

    const confirmedAt = new Date().toISOString();
    await setClientConfirmation(rfpReq.storagePath, {
      confirmedAt,
      additionalDocsNoted: body.additionalDocsNoted ?? null,
    });
    const finalManifest = await setStatus(rfpReq.storagePath, "client-confirmed");

    // Flip DB status too
    await db
      .update(rfpRequests)
      .set({ status: "client-confirmed", lastUpdated: new Date() })
      .where(eq(rfpRequests.id, rfpReq.id));

    // Clear session
    await db
      .delete(rfpSessions)
      .where(
        and(
          eq(rfpSessions.rfpRequestId, rfpReq.id),
          eq(rfpSessions.clientUserId, userId),
        ),
      );

    // Re-read to return the authoritative manifest
    const manifest = await readManifest(rfpReq.storagePath).catch(() => finalManifest);

    return NextResponse.json({ ok: true, manifest });
  } catch (err) {
    console.error("[rfp confirm] failed:", err);
    return NextResponse.json({ error: "Confirm failed" }, { status: 500 });
  }
}
