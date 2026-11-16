import { NextRequest, NextResponse } from "next/server";
import { requireDiscoveryApi } from "@/lib/discovery/api-auth";
import { db, pool } from "@/lib/db";
import { documents, matters, staff, discoverySets } from "@/lib/schema";
import { eq } from "drizzle-orm";
import { writeFile } from "fs/promises";
import { join } from "path";
import { createHash, randomUUID } from "crypto";
import { ensureMatterFolder } from "@/lib/matter-folder";
import { MAX_DISCOVERY_SET_FILE_BYTES } from "@/lib/upload-limits";

const MAX_FILE_SIZE = MAX_DISCOVERY_SET_FILE_BYTES; // 50MB // UPLOAD-LIMIT-MARKER
const ALLOWED_EXTENSIONS = new Set(["pdf", "docx", "doc"]);
const ALLOWED_MIMES = new Set([
  "application/pdf",
  "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
  "application/msword",
]);

function inferSetTypeFromPracticeArea(pa: string | null): string | null {
  if (!pa) return null;
  // v3 practice_area_slug values
  if (pa === "criminal_defense") return "criminal_packet";
  return null;
}

function sanitizeFilename(name: string): string {
  return name
    .replace(/[/\\:*?"<>|]/g, "_")
    .replace(/\.{2,}/g, ".")
    .slice(0, 200);
}

/**
 * POST /api/matters/[id]/discovery/upload
 * Upload a discovery document. Saves the file into the matter's canonical
 * folder (/mnt/storage/clients/<internal_number>/) and creates the documents
 * row + discovery_sets row. Does NOT process the document — use /process.
 * Staff/attorney auth required.
 */
export async function POST(
  request: NextRequest,
  { params }: { params: Promise<{ id: string }> },
) {
  const gate = await requireDiscoveryApi();
  if ("response" in gate) return gate.response;
  const staffId = gate.staff?.id ?? null;

  const { id: matterId } = await params;

  const [matter] = await db
    .select({
      id: matters.id,
      internalNumber: matters.internalNumber,
      practiceArea: matters.practiceAreaSlug,
    })
    .from(matters)
    .where(eq(matters.id, matterId));

  if (!matter) {
    return NextResponse.json({ error: "Matter not found" }, { status: 404 });
  }

  const formData = await request.formData();
  const file = formData.get("file") as File | null;
  let setType = (formData.get("setType") as string | null)?.trim() || null;

  if (!file) {
    return NextResponse.json({ error: "No file provided" }, { status: 400 });
  }

  // Auto-detect setType from practice area if not explicitly provided
  if (!setType) {
    setType = inferSetTypeFromPracticeArea(matter.practiceArea);
  }

  if (!setType || !["questions_to_client", "opposing_answers", "criminal_packet"].includes(setType)) {
    return NextResponse.json(
      { error: "setType must be 'questions_to_client', 'opposing_answers', or 'criminal_packet'" },
      { status: 400 },
    );
  }

  if (file.size > MAX_FILE_SIZE) { // UPLOAD-LIMIT-MARKER
    return NextResponse.json({ error: "File exceeds 50MB limit" }, { status: 400 });
  }

  const ext = file.name.toLowerCase().split(".").pop() || "";
  if (!ALLOWED_EXTENSIONS.has(ext)) {
    return NextResponse.json(
      { error: `File type ".${ext}" is not allowed. Supported: PDF, DOCX, DOC` },
      { status: 400 },
    );
  }

  if (!ALLOWED_MIMES.has(file.type)) {
    return NextResponse.json(
      { error: `MIME type "${file.type}" is not allowed` },
      { status: 400 },
    );
  }

  const buffer = Buffer.from(await file.arrayBuffer());
  const safeName = sanitizeFilename(file.name);
  const contentHash = createHash("sha256").update(buffer).digest("hex");

  // Save into the canonical matter folder (keyed to internal_number; UUID
  // fallback only for a legacy numberless matter — same as documents/stream).
  const folderKey = matter.internalNumber || matterId;
  const matterDir = await ensureMatterFolder(folderKey);
  const uid = randomUUID().slice(0, 8);
  const absPath = join(matterDir, `${uid}-${safeName}`);
  await writeFile(absPath, buffer);

  // documents row + doc_uploaded event (house pattern from documents/stream)
  const [doc] = await db
    .insert(documents)
    .values({
      matterId,
      uploadedByStaffId: staffId,
      source: "manual_upload",
      originalFileName: file.name,
      displayName: file.name,
      fileRef: absPath,
      fileSize: file.size,
      mimeType: file.type,
      fileType: ext,
      contentHash,
      docTypeSlug: "discovery_response",
      description: `Discovery document (${setType})`,
      status: "active",
      visibility: "private",
    })
    .returning();

  await pool.query(
    `INSERT INTO events (matter_id, actor_staff_id, event_type_slug, occurred_at, artifact_type, artifact_id, notes)
     VALUES ($1, $2, 'doc_uploaded', NOW(), 'document', $3, $4)`,
    [matterId, staffId, doc.id, file.name],
  );

  // Create discovery_sets record — status "uploaded", ready for processing
  const [discoverySet] = await db
    .insert(discoverySets)
    .values({
      matterId,
      setType,
      sourceDocumentId: doc.id,
      sourceFilename: safeName,
      status: "uploaded",
      createdBy: gate.staff?.email ?? gate.actorLabel,
    })
    .returning();

  return NextResponse.json({
    success: true,
    discoverySetId: discoverySet.id,
    status: "uploaded",
    message: "Document uploaded. Click Process to begin extraction.",
  });
}
