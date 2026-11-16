import { NextRequest, NextResponse } from "next/server";
import { requireDiscoveryApi } from "@/lib/discovery/api-auth";
import { db } from "@/lib/db";
import { documents, discoverySets, discoveryQuestions, discoveryEntities } from "@/lib/schema";
import { eq } from "drizzle-orm";
import { startSetProcessing } from "@/lib/discovery/run-set-processing";

/**
 * POST /api/matters/[id]/discovery/[setId]/process
 * Trigger processing on an uploaded discovery document.
 * Reads the file from disk, parses (with OCR if needed), extracts questions or analyzes answers.
 * This is intentionally a separate step from upload — OCR can take minutes for scanned docs.
 */
export async function POST(
  request: NextRequest,
  { params }: { params: Promise<{ id: string; setId: string }> },
) {
  const gate = await requireDiscoveryApi();
  if ("response" in gate) return gate.response;

  const { id: matterId, setId } = await params;

  // Load the discovery set
  const [set] = await db
    .select()
    .from(discoverySets)
    .where(eq(discoverySets.id, setId));

  if (!set || set.matterId !== matterId) {
    return NextResponse.json({ error: "Discovery set not found" }, { status: 404 });
  }

  // A finished answers-received set can be rerun (e.g. after changing a pass's model).
  const rerunnable = set.setType === "opposing_answers" && set.status === "ready";
  if (!rerunnable && !["uploaded", "error", "parsed"].includes(set.status)) {
    return NextResponse.json(
      { error: `Cannot process: status is "${set.status}". Only "uploaded", "error", or "parsed" sets can be processed.` },
      { status: 400 },
    );
  }

  // Clean up stale data from previous failed processing attempts
  if (set.status === "error" || set.status === "parsed" || rerunnable) {
    await db.delete(discoveryQuestions).where(eq(discoveryQuestions.discoverySetId, setId));
    await db.delete(discoveryEntities).where(eq(discoveryEntities.discoverySetId, setId));
  }

  // Get the source document file path
  if (!set.sourceDocumentId) {
    return NextResponse.json({ error: "No source document linked" }, { status: 400 });
  }

  const [doc] = await db
    .select({ fileRef: documents.fileRef, fileName: documents.displayName })
    .from(documents)
    .where(eq(documents.id, set.sourceDocumentId));

  if (!doc?.fileRef) {
    return NextResponse.json({ error: "Source file not found on disk" }, { status: 400 });
  }

  // Mark as processing; processing continues in background (lib/discovery/run-set-processing.ts).
  // The UI will poll status via the GET endpoint
  await startSetProcessing(set, doc.fileRef);

  return NextResponse.json({
    success: true,
    discoverySetId: setId,
    status: "processing",
    message: "Processing started. This page will update when complete.",
  });
}
