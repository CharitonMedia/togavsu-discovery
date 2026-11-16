import { NextRequest, NextResponse } from "next/server";
import { promises as fs } from "fs";
import { join } from "path";
import { and, eq } from "drizzle-orm";
import { db } from "@/db";
import { rfpSessions } from "@/db/schema";
import {
  getAuthedClient,
  getOrCreateSession,
  loadRfpRequestForClient,
  type InProgressUpload,
} from "@/lib/discovery/rfp-portal-auth";

/**
 * POST /api/portal/discovery/rfp/requests/[requestId]/remove-upload
 * Body: { filename }. Removes the file from uploads/ and drops it from the
 * session's inProgressUploads. If the request is already confirmed, reject
 * with 400 — confirmed uploads are removed via a firm-side workflow.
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
  const { userId, contactId } = authed.ctx;
  const { requestId } = await params;

  let body: { filename?: string };
  try {
    body = await request.json();
  } catch {
    return NextResponse.json({ error: "Invalid JSON body" }, { status: 400 });
  }
  const filename = (body.filename ?? "").trim();
  if (!filename) {
    return NextResponse.json({ error: "filename is required" }, { status: 400 });
  }
  // Guard against traversal
  if (filename.includes("/") || filename.includes("\\") || filename.includes("..")) {
    return NextResponse.json({ error: "Invalid filename" }, { status: 400 });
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
        { error: "Confirmed uploads must be removed by the firm." },
        { status: 400 },
      );
    }

    // Remove from session
    const session = await getOrCreateSession(rfpReq.id, userId);
    const uploads = (session.inProgressUploads as InProgressUpload[] | null) ?? [];
    const remaining = uploads.filter((u) => u.filename !== filename);

    await db
      .update(rfpSessions)
      .set({
        inProgressUploads: remaining,
        lastActiveAt: new Date(),
      })
      .where(
        and(
          eq(rfpSessions.rfpRequestId, rfpReq.id),
          eq(rfpSessions.clientUserId, userId),
        ),
      );

    // Delete the file on disk (best-effort — ignore ENOENT)
    const filePath = join(rfpReq.storagePath, "uploads", filename);
    try {
      await fs.unlink(filePath);
    } catch (err: unknown) {
      const e = err as NodeJS.ErrnoException;
      if (e.code !== "ENOENT") {
        console.warn(`[rfp remove-upload] fs.unlink ${filePath}:`, err);
      }
    }

    return NextResponse.json({ ok: true });
  } catch (err) {
    console.error("[rfp remove-upload] failed:", err);
    return NextResponse.json({ error: "Internal server error" }, { status: 500 });
  }
}
