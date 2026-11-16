import { requireDiscoveryApi } from "@/lib/discovery/api-auth";
import { NextRequest, NextResponse } from "next/server";
import { db } from "@/lib/db";
import { discoverySets } from "@/lib/schema";
import { and, eq, isNull } from "drizzle-orm";
import { fileClientFormPdf } from "@/lib/discovery/client-form-pdf";

/**
 * POST /api/matters/[id]/discovery/[setId]/approve
 * "Approved for client". Only in staff_review (409 otherwise). Stamps
 * approved_for_client_at/by and files the "Discovery questions for <client>"
 * PDF on the matter. Idempotent: an already-approved set returns its stamp and
 * current form without filing another. Returns { approvedForClientAt,
 * approvedForClientBy, clientFormDocumentId, alreadyApproved }.
 *
 * DELETE same route: un-approve (still staff_review only). Idempotent.
 */

type Params = { params: Promise<{ id: string; setId: string }> };

async function loadSet(matterId: string, setId: string) {
  const [set] = await db
    .select({
      id: discoverySets.id,
      matterId: discoverySets.matterId,
      status: discoverySets.status,
      approvedForClientAt: discoverySets.approvedForClientAt,
      approvedForClientBy: discoverySets.approvedForClientBy,
      clientFormDocumentId: discoverySets.clientFormDocumentId,
    })
    .from(discoverySets)
    .where(eq(discoverySets.id, setId));
  if (!set || set.matterId !== matterId) {
    return { response: NextResponse.json({ error: "Discovery set not found" }, { status: 404 }) };
  }
  if (set.status !== "staff_review") {
    return {
      response: NextResponse.json(
        { error: `Approval can only change in staff review (status is "${set.status}")` },
        { status: 409 },
      ),
    };
  }
  return { set };
}

export async function POST(_request: NextRequest, { params }: Params) {
  const gate = await requireDiscoveryApi();
  if ("response" in gate) return gate.response;
  const { id: matterId, setId } = await params;

  const loaded = await loadSet(matterId, setId);
  if ("response" in loaded) return loaded.response;
  const { set } = loaded;

  if (set.approvedForClientAt) {
    return NextResponse.json({
      approvedForClientAt: set.approvedForClientAt.toISOString(),
      approvedForClientBy: set.approvedForClientBy,
      clientFormDocumentId: set.clientFormDocumentId,
      alreadyApproved: true,
    });
  }

  // Claim the approval first so two concurrent clicks file one form, not two.
  const now = new Date();
  const claimed = await db
    .update(discoverySets)
    .set({ approvedForClientAt: now, approvedForClientBy: gate.actorLabel, updatedAt: now })
    .where(and(eq(discoverySets.id, setId), eq(discoverySets.status, "staff_review"), isNull(discoverySets.approvedForClientAt)))
    .returning({ id: discoverySets.id });
  if (claimed.length === 0) {
    return NextResponse.json({ error: "Set changed while approving; reload and try again" }, { status: 409 });
  }

  let docId: string | null;
  try {
    docId = await fileClientFormPdf(setId, set.clientFormDocumentId);
    if (!docId) throw new Error("set or matter not found while filing the form");
  } catch (err) {
    // No filed form = not approved. Roll the stamp back so Share stays locked.
    await db
      .update(discoverySets)
      .set({ approvedForClientAt: null, approvedForClientBy: null })
      .where(eq(discoverySets.id, setId));
    console.error("[DISCOVERY] client form PDF failed:", err);
    return NextResponse.json({ error: "Could not file the client form PDF; not approved" }, { status: 500 });
  }

  await db.update(discoverySets).set({ clientFormDocumentId: docId }).where(eq(discoverySets.id, setId));

  return NextResponse.json({
    approvedForClientAt: now.toISOString(),
    approvedForClientBy: gate.actorLabel,
    clientFormDocumentId: docId,
    alreadyApproved: false,
  });
}

export async function DELETE(_request: NextRequest, { params }: Params) {
  const gate = await requireDiscoveryApi();
  if ("response" in gate) return gate.response;
  const { id: matterId, setId } = await params;

  const loaded = await loadSet(matterId, setId);
  if ("response" in loaded) return loaded.response;

  await db
    .update(discoverySets)
    .set({ approvedForClientAt: null, approvedForClientBy: null, updatedAt: new Date() })
    .where(eq(discoverySets.id, setId));
  return NextResponse.json({ approvedForClientAt: null, approvedForClientBy: null });
}
