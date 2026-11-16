import { requireDiscoveryApi } from "@/lib/discovery/api-auth";
import { NextRequest, NextResponse } from "next/server";
import { db } from "@/lib/db";
import { discoverySets, matters } from "@/lib/schema";
import { eq } from "drizzle-orm";

/**
 * GET /api/matters/[id]/discovery
 * Returns all discovery sets for a matter.
 * Staff/attorney auth required.
 */
export async function GET(
  _request: NextRequest,
  { params }: { params: Promise<{ id: string }> },
) {
  const gate = await requireDiscoveryApi();
  if ("response" in gate) return gate.response;
  const role = gate.role;

  const { id: matterId } = await params;

  // Verify matter exists
  const [matter] = await db
    .select({ id: matters.id })
    .from(matters)
    .where(eq(matters.id, matterId));

  if (!matter) {
    return NextResponse.json({ error: "Matter not found" }, { status: 404 });
  }

  const sets = await db
    .select()
    .from(discoverySets)
    .where(eq(discoverySets.matterId, matterId))
    .orderBy(discoverySets.createdAt);

  const result = sets.map((s) => {
    // Extract flag count from analysis for opposing answer sets
    let flagCount: number | null = null;
    if (s.setType === "opposing_answers" && s.analysis) {
      const analysis = s.analysis as { flags?: unknown[] };
      flagCount = Array.isArray(analysis.flags) ? analysis.flags.length : 0;
    }

    return {
      id: s.id,
      matterId: s.matterId,
      setType: s.setType,
      sourceDocumentId: s.sourceDocumentId,
      sourceFilename: s.sourceFilename,
      status: s.status,
      discoveryType: s.discoveryTypeOverride ?? s.discoveryType,
      documentTitle: s.documentTitle,
      servingParty: s.servingParty,
      dateServed: s.dateServed,
      responseDeadline: s.responseDeadline,
      processingError: s.processingError,
      flagCount,
      createdBy: s.createdBy,
      createdAt: s.createdAt.toISOString(),
      updatedAt: s.updatedAt.toISOString(),
      staffReviewedAt: s.staffReviewedAt?.toISOString() ?? null,
      staffReviewedBy: s.staffReviewedBy,
      clientNotifiedAt: s.clientNotifiedAt?.toISOString() ?? null,
      clientSubmittedAt: s.clientSubmittedAt?.toISOString() ?? null,
    };
  });

  return NextResponse.json({ discoverySets: result });
}
