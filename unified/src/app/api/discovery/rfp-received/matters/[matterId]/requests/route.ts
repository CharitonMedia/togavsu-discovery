import { requireDiscoveryApi } from "@/lib/discovery/api-auth";
import { NextRequest, NextResponse } from "next/server";
import { and, eq, inArray, desc } from "drizzle-orm";
import { db } from "@/lib/db";
import { rfpMatters, rfpRequests, rfpTier1Jobs } from "@/lib/schema";

/**
 * GET /api/discovery/rfp-received/matters/[matterId]/requests
 * Returns received-track requests for a matter, with latest Tier 1 job summary.
 */
export async function GET(
  _request: NextRequest,
  { params }: { params: Promise<{ matterId: string }> },
) {
  const gate = await requireDiscoveryApi();
  if ("response" in gate) return gate.response;
  const role = gate.role;

  const { matterId } = await params;

  const matterRows = await db
    .select()
    .from(rfpMatters)
    .where(eq(rfpMatters.id, matterId))
    .limit(1);
  if (matterRows.length === 0) {
    return NextResponse.json({ error: "Matter not found" }, { status: 404 });
  }

  try {
    const reqs = await db
      .select()
      .from(rfpRequests)
      .where(
        and(
          eq(rfpRequests.rfpMatterId, matterId),
          inArray(rfpRequests.track, ["rfp_received", "rogs_received"]),
        ),
      )
      .orderBy(rfpRequests.requestId);

    const requestIds = reqs.map((r) => r.id);
    const latestByRequest = new Map<string, {
      id: string;
      status: string;
      triggeredAt: Date;
      completedAt: Date | null;
      error: string | null;
    }>();

    if (requestIds.length > 0) {
      const jobs = await db
        .select()
        .from(rfpTier1Jobs)
        .where(inArray(rfpTier1Jobs.rfpRequestId, requestIds))
        .orderBy(desc(rfpTier1Jobs.triggeredAt));

      for (const j of jobs) {
        if (!latestByRequest.has(j.rfpRequestId)) {
          latestByRequest.set(j.rfpRequestId, {
            id: j.id,
            status: j.status,
            triggeredAt: j.triggeredAt,
            completedAt: j.completedAt,
            error: j.error,
          });
        }
      }
    }

    return NextResponse.json({
      matter: {
        id: matterRows[0].id,
        matterId: matterRows[0].matterId,
        caseName: matterRows[0].caseName,
        clientName: matterRows[0].clientName,
      },
      requests: reqs.map((r) => ({
        id: r.id,
        requestId: r.requestId,
        track: r.track,
        status: r.status,
        requestText: r.requestText,
        activatedAt: r.activatedAt,
        latestTier1Job: latestByRequest.get(r.id) ?? null,
      })),
    });
  } catch (err) {
    console.error("[staff/rfp-received/matters/requests] error:", err);
    return NextResponse.json(
      { error: (err as Error).message || "Internal error" },
      { status: 500 },
    );
  }
}
