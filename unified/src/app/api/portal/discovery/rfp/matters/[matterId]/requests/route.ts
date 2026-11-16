import { NextRequest, NextResponse } from "next/server";
import { and, asc, eq } from "drizzle-orm";
import { db } from "@/db";
import { rfpRequests } from "@/db/schema";
import { getAuthedClient, loadRfpMatterForClient } from "@/lib/discovery/rfp-portal-auth";

/**
 * GET /api/portal/discovery/rfp/matters/[matterId]/requests
 * List rfp_requests on the rfp_matter restricted to track = 'rfp_served'.
 */
export async function GET(
  _request: NextRequest,
  { params }: { params: Promise<{ matterId: string }> },
) {
  const authed = await getAuthedClient();
  if (!authed.ok) {
    return NextResponse.json(
      { error: authed.status === 401 ? "Unauthorized" : "Forbidden" },
      { status: authed.status },
    );
  }
  const { contactId } = authed.ctx;
  const { matterId } = await params;

  try {
    const matter = await loadRfpMatterForClient(contactId, matterId);
    if (!matter) {
      return NextResponse.json({ error: "Not found" }, { status: 404 });
    }

    const rows = await db
      .select()
      .from(rfpRequests)
      .where(
        and(
          eq(rfpRequests.rfpMatterId, matter.id),
          eq(rfpRequests.track, "rfp_served"),
        ),
      )
      .orderBy(asc(rfpRequests.requestId));

    return NextResponse.json({
      requests: rows.map((r) => ({
        id: r.id,
        requestId: r.requestId,
        status: r.status,
        requestText: r.requestText,
        lastUpdated: r.lastUpdated,
      })),
    });
  } catch (err) {
    console.error("[rfp/matters/[id]/requests GET] failed:", err);
    return NextResponse.json({ error: "Internal server error" }, { status: 500 });
  }
}
