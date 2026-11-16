import { NextRequest, NextResponse } from "next/server";
import { promises as fs } from "fs";
import { join, resolve, sep } from "path";
import { eq } from "drizzle-orm";
import { requireDiscoveryApi } from "@/lib/discovery/api-auth";
import { db } from "@/lib/db";
import { rfpRequests } from "@/lib/schema";
import { addUpload } from "@/lib/discovery/rfp-manifest";
import type { ManifestUpload } from "@/lib/discovery/rfp-types";
import { validateUpload } from "@/lib/uploads/validate-upload";
import { MAX_RFP_RECEIVED_FILE_BYTES } from "@/lib/upload-limits";

export const runtime = "nodejs";

const MAX_FILE_SIZE = MAX_RFP_RECEIVED_FILE_BYTES; // 25MB // UPLOAD-LIMIT-MARKER
const ALLOWED_EXTS = ["pdf", "docx", "doc"];
const ALLOWED_MIMES = [
  "application/pdf",
  "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
  "application/msword",
];

/**
 * POST /api/discovery/rfp-received/requests/[requestId]/upload
 * Accepts multipart file[] uploads. Writes each to the request's raw/ folder
 * and appends a manifest.json uploads[] entry with disposition 'uploaded'.
 * Tier 1 processing is triggered separately.
 */
export async function POST(
  request: NextRequest,
  { params }: { params: Promise<{ requestId: string }> },
) {
  const gate = await requireDiscoveryApi();
  if ("response" in gate) return gate.response;
  const role = gate.role;

  const { requestId } = await params;

  const rows = await db
    .select()
    .from(rfpRequests)
    .where(eq(rfpRequests.id, requestId))
    .limit(1);
  if (rows.length === 0) {
    return NextResponse.json({ error: "Request not found" }, { status: 404 });
  }
  const req = rows[0];
  if (req.track !== "rfp_received" && req.track !== "rogs_received") {
    return NextResponse.json(
      { error: `Upload requires a received-track request (found ${req.track})` },
      { status: 400 },
    );
  }

  let formData: FormData;
  try {
    formData = await request.formData();
  } catch {
    return NextResponse.json({ error: "Invalid multipart body" }, { status: 400 });
  }

  const files = formData.getAll("files").filter((f): f is File => f instanceof File);
  if (files.length === 0) {
    return NextResponse.json({ error: "No files provided under 'files'" }, { status: 400 });
  }

  const rawDir = join(req.storagePath, "raw");
  await fs.mkdir(rawDir, { recursive: true });

  const uploadedBy = gate.staff?.name || gate.staff?.email || gate.actorLabel;
  const uploaded: { filename: string }[] = [];
  const rawDirResolved = resolve(rawDir);

  try {
    for (const file of files) {
      const buf = Buffer.from(await file.arrayBuffer());
      const v = validateUpload(file, buf, {
        maxBytes: MAX_FILE_SIZE, // UPLOAD-LIMIT-MARKER
        allowedExts: ALLOWED_EXTS,
        allowedMimes: ALLOWED_MIMES,
      });
      if (!v.ok) {
        return NextResponse.json({ error: `${file.name}: ${v.error}` }, { status: v.status });
      }

      const destPath = join(rawDir, v.safeName);
      // The sanitized name carries no separators, but confirm the resolved
      // path still cannot escape rawDir before writing (path-traversal guard).
      const destResolved = resolve(destPath);
      if (destResolved !== rawDirResolved && !destResolved.startsWith(rawDirResolved + sep)) {
        return NextResponse.json({ error: "Invalid filename" }, { status: 400 });
      }
      await fs.writeFile(destPath, buf);

      const entry: ManifestUpload = {
        filename: v.safeName,
        uploaded_at: new Date().toISOString(),
        uploaded_by: uploadedBy,
        disposition: "uploaded",
        ai_quality_check: { passed: null, notes: null },
        ai_responsiveness_check: {
          assessment: null,
          notes: null,
          checked_at: null,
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
      await addUpload(req.storagePath, entry);
      uploaded.push({ filename: v.safeName });
    }
  } catch (err) {
    console.error("[staff/rfp-received/upload] error:", err);
    return NextResponse.json(
      { error: (err as Error).message || "Upload failed" },
      { status: 500 },
    );
  }

  return NextResponse.json({ ok: true, uploaded });
}
