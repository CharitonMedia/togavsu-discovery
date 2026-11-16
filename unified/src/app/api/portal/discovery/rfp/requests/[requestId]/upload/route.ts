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
import { readManifest } from "@/lib/discovery/rfp-manifest";
import { checkResponsiveness } from "@/lib/discovery/rfp-ai-responsiveness";
import { validateUpload } from "@/lib/uploads/validate-upload";
import { MAX_PORTAL_RFP_FILE_BYTES } from "@/lib/upload-limits";

const MAX_FILE_SIZE = MAX_PORTAL_RFP_FILE_BYTES; // 25MB // UPLOAD-LIMIT-MARKER

// Client discovery-response evidence set (mirrors the discovery-sets upload
// allow-list). Magic-byte sniffing covers pdf/jpg/png/docx; the rest are gated
// by extension + MIME only (validateMagicBytes passes unknown types through).
const ALLOWED_EXTS = ["pdf", "jpg", "jpeg", "png", "docx", "doc", "txt", "xlsx", "xls", "csv"];
const ALLOWED_MIMES = [
  "application/pdf",
  "image/jpeg",
  "image/png",
  "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
  "application/msword",
  "text/plain",
  "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
  "application/vnd.ms-excel",
  "text/csv",
];

function sanitizeFilename(name: string): string {
  return name
    .replace(/[/\\:*?"<>|]/g, "_")
    .replace(/\.{2,}/g, ".")
    .slice(0, 200);
}

/**
 * POST /api/portal/discovery/rfp/requests/[requestId]/upload
 * Single-file upload into the request's uploads/ folder (under the matter
 * folder on Render-1). Appends to the client's in-progress session list.
 * Does NOT modify manifest.json — that happens only on /confirm.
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

  try {
    const loaded = await loadRfpRequestForClient(contactId, requestId);
    if (!loaded) return NextResponse.json({ error: "Not found" }, { status: 404 });
    const { request: rfpReq } = loaded;

    if (rfpReq.track !== "rfp_served") {
      return NextResponse.json({ error: "Not found" }, { status: 404 });
    }

    if (rfpReq.status !== "incomplete") {
      return NextResponse.json(
        { error: "This request is no longer open for uploads." },
        { status: 400 },
      );
    }

    const form = await request.formData();
    const file = form.get("file") as File | null;
    if (!file) {
      return NextResponse.json({ error: "No file provided" }, { status: 400 });
    }
    if (file.size === 0) {
      return NextResponse.json({ error: "File is empty" }, { status: 400 });
    }
    if (file.size > MAX_FILE_SIZE) { // UPLOAD-LIMIT-MARKER
      return NextResponse.json({ error: "File exceeds 25MB limit" }, { status: 400 });
    }

    const buffer = Buffer.from(await file.arrayBuffer());

    // MIME + magic-byte gate (size/empty already checked above). Keeps this
    // route's own sanitizeFilename + collision handling for storage.
    const v = validateUpload(file, buffer, {
      maxBytes: MAX_FILE_SIZE, // UPLOAD-LIMIT-MARKER
      allowedExts: ALLOWED_EXTS,
      allowedMimes: ALLOWED_MIMES,
    });
    if (!v.ok) {
      return NextResponse.json({ error: v.error }, { status: v.status });
    }

    // Read manifest for request text (source of truth for request_text).
    let manifestRequestText: string | null = rfpReq.requestText ?? null;
    try {
      const manifest = await readManifest(rfpReq.storagePath);
      manifestRequestText = manifest.request_text ?? manifestRequestText;
    } catch (err) {
      console.warn(`[rfp upload ${requestId}] manifest read failed, using DB text:`, err);
    }

    // Resolve target path in uploads/ with collision-safe naming
    const uploadsDir = join(rfpReq.storagePath, "uploads");
    await fs.mkdir(uploadsDir, { recursive: true });

    let safeName = sanitizeFilename(file.name);
    const targetPath = join(uploadsDir, safeName);
    try {
      await fs.access(targetPath);
      // Collision — prefix with timestamp
      const ts = new Date().toISOString().replace(/[:.]/g, "-");
      safeName = `${ts}_${safeName}`;
    } catch {
      // No collision, keep original
    }
    const finalPath = join(uploadsDir, safeName);
    await fs.writeFile(finalPath, buffer);

    // Immediate AI responsiveness verdict for the client.
    const ai = await checkResponsiveness({
      filename: safeName,
      mimeType: file.type,
      fileBuffer: buffer,
      requestText: manifestRequestText,
    });

    // Append to session.inProgressUploads
    const existing = await getOrCreateSession(rfpReq.id, userId);
    const currentUploads = (existing.inProgressUploads as InProgressUpload[] | null) ?? [];
    const newUpload: InProgressUpload = {
      filename: safeName,
      uploadedAt: new Date().toISOString(),
      aiResponsivenessCheck: {
        assessment: ai.assessment,
        notes: ai.notes,
        checkedAt: ai.checkedAt,
      },
    };
    const updatedUploads = [...currentUploads, newUpload];

    const [updatedSession] = await db
      .update(rfpSessions)
      .set({
        inProgressUploads: updatedUploads,
        lastActiveAt: new Date(),
      })
      .where(
        and(
          eq(rfpSessions.rfpRequestId, rfpReq.id),
          eq(rfpSessions.clientUserId, userId),
        ),
      )
      .returning();

    return NextResponse.json({
      upload: {
        filename: safeName,
        aiResponsivenessCheck: newUpload.aiResponsivenessCheck,
      },
      session: {
        inProgressUploads: updatedSession.inProgressUploads ?? [],
        lastActiveAt: updatedSession.lastActiveAt,
      },
    });
  } catch (err) {
    console.error("[rfp upload POST] failed:", err);
    return NextResponse.json({ error: "Upload failed" }, { status: 500 });
  }
}
