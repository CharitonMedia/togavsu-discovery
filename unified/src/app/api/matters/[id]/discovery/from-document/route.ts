import { NextRequest, NextResponse } from "next/server";
import { requireDiscoveryApi } from "@/lib/discovery/api-auth";
import { db, pool } from "@/lib/db";
import { discoverySets } from "@/lib/schema";
import { hasServableFile } from "@/lib/portal/storage";
import { discoverySourceFilename } from "@/lib/discovery/source-file-type";
import { startSetProcessing } from "@/lib/discovery/run-set-processing";

const SET_TYPES = ["questions_to_client", "opposing_answers"];

/**
 * POST /api/matters/[id]/discovery/from-document
 * Body: { documentId, setType: "questions_to_client" | "opposing_answers" }
 * Start a discovery set from a document already in the matter (no file copy:
 * the set's source_document_id points at it), then start processing.
 * Returns { setId }; poll GET .../discovery/[setId] for status.
 */
export async function POST(
  request: NextRequest,
  { params }: { params: Promise<{ id: string }> },
) {
  const gate = await requireDiscoveryApi();
  if ("response" in gate) return gate.response;

  const { id: matterId } = await params;
  const body = await request.json().catch(() => null);
  const documentId = typeof body?.documentId === "string" ? body.documentId : "";
  const setType = typeof body?.setType === "string" ? body.setType : "";

  if (!/^[0-9a-f-]{36}$/i.test(documentId)) {
    return NextResponse.json({ error: "documentId is required" }, { status: 400 });
  }
  if (!SET_TYPES.includes(setType)) {
    return NextResponse.json(
      { error: "setType must be 'questions_to_client' or 'opposing_answers'" },
      { status: 400 },
    );
  }

  const { rows } = await pool.query(
    `SELECT id, matter_id, original_file_name, file_ref, mime_type
       FROM documents WHERE id = $1 AND status != 'deleted'`,
    [documentId],
  );
  const doc = rows[0];
  if (!doc || doc.matter_id !== matterId) {
    return NextResponse.json({ error: "Document not found on this matter" }, { status: 404 });
  }
  if (!hasServableFile(doc.file_ref)) {
    return NextResponse.json({ error: "Document has no file" }, { status: 400 });
  }
  const sourceFilename = discoverySourceFilename(doc);
  if (!sourceFilename) {
    return NextResponse.json({ error: "Only PDF, DOC or DOCX documents can start a discovery set" }, { status: 400 });
  }

  const [set] = await db
    .insert(discoverySets)
    .values({
      matterId,
      setType,
      sourceDocumentId: doc.id,
      sourceFilename: sourceFilename.replace(/[/\\:*?"<>|]/g, "_").slice(-200),
      status: "uploaded",
      createdBy: gate.staff?.email ?? gate.actorLabel,
    })
    .returning();

  await startSetProcessing(set, doc.file_ref);

  return NextResponse.json({ setId: set.id });
}
