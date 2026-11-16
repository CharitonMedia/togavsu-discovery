import { NextResponse } from "next/server";
import { and, eq, inArray, sql } from "drizzle-orm";
import { db } from "@/db";
import { matterParties, rfpMatters, rfpRequests } from "@/db/schema";
import { getAuthedClient } from "@/lib/discovery/rfp-portal-auth";

/**
 * GET /api/portal/discovery/rfp/matters
 * List all rfp_matters the authenticated client has access to (via
 * matter_parties role "client"), with per-matter request counts for the
 * served track (the only track clients respond to).
 */
export async function GET() {
  const authed = await getAuthedClient();
  if (!authed.ok) {
    return NextResponse.json(
      { error: authed.status === 401 ? "Unauthorized" : "Forbidden" },
      { status: authed.status },
    );
  }
  const { contactId } = authed.ctx;

  try {
    const roles = await db
      .select({ matterId: matterParties.matterId })
      .from(matterParties)
      .where(and(eq(matterParties.contactId, contactId), eq(matterParties.role, "client")));

    if (roles.length === 0) return NextResponse.json({ matters: [] });
    const matterIds = roles.map((r) => r.matterId);

    const rfps = await db
      .select()
      .from(rfpMatters)
      .where(inArray(rfpMatters.matterId, matterIds));

    if (rfps.length === 0) return NextResponse.json({ matters: [] });

    const rfpIds = rfps.map((r) => r.id);

    const counts = await db
      .select({
        rfpMatterId: rfpRequests.rfpMatterId,
        status: rfpRequests.status,
        count: sql<number>`count(*)::int`,
      })
      .from(rfpRequests)
      .where(
        and(
          inArray(rfpRequests.rfpMatterId, rfpIds),
          eq(rfpRequests.track, "rfp_served"),
        ),
      )
      .groupBy(rfpRequests.rfpMatterId, rfpRequests.status);

    const countMap = new Map<string, { pending: number; confirmed: number; total: number }>();
    for (const r of rfps) {
      countMap.set(r.id, { pending: 0, confirmed: 0, total: 0 });
    }
    for (const row of counts) {
      const entry = countMap.get(row.rfpMatterId)!;
      entry.total += row.count;
      if (row.status === "incomplete") entry.pending += row.count;
      else entry.confirmed += row.count;
    }

    const result = rfps.map((r) => ({
      id: r.id,
      caseName: r.caseName,
      clientName: r.clientName,
      requestCounts: countMap.get(r.id) ?? { pending: 0, confirmed: 0, total: 0 },
    }));

    return NextResponse.json({ matters: result });
  } catch (err) {
    console.error("[rfp/matters GET] failed:", err);
    return NextResponse.json({ error: "Internal server error" }, { status: 500 });
  }
}
