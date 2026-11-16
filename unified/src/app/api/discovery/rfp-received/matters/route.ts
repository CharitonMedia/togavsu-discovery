import { requireDiscoveryApi } from "@/lib/discovery/api-auth";
import { NextRequest, NextResponse } from "next/server";
import { inArray } from "drizzle-orm";
import { db } from "@/lib/db";
import { rfpMatters, rfpRequests } from "@/lib/schema";

/**
 * GET /api/discovery/rfp-received/matters
 * Returns all rfp_matters with received-track status counts.
 */
export async function GET(_request: NextRequest) {
  const gate = await requireDiscoveryApi();
  if ("response" in gate) return gate.response;
  const role = gate.role;

  try {
    const allMatters = await db.select().from(rfpMatters);

    const receivedReqs = await db
      .select()
      .from(rfpRequests)
      .where(inArray(rfpRequests.track, ["rfp_received", "rogs_received"]));

    const byMatter = new Map<string, Record<string, number>>();
    for (const r of receivedReqs) {
      const bucket = byMatter.get(r.rfpMatterId) ?? {};
      bucket[r.status] = (bucket[r.status] ?? 0) + 1;
      byMatter.set(r.rfpMatterId, bucket);
    }

    const matters = allMatters
      .map((m) => ({
        id: m.id,
        matterId: m.matterId,
        caseName: m.caseName,
        clientName: m.clientName,
        provisionedAt: m.provisionedAt,
        receivedCounts: byMatter.get(m.id) ?? {},
      }))
      // Show only matters with received-track activity
      .filter((m) => Object.keys(m.receivedCounts).length > 0);

    return NextResponse.json({ matters });
  } catch (err) {
    console.error("[staff/rfp-received/matters] error:", err);
    return NextResponse.json(
      { error: (err as Error).message || "Internal error" },
      { status: 500 },
    );
  }
}
