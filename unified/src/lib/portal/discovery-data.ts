import { db } from "@/db";
import { discoverySets, rfpMatters, rfpRequests } from "@/db/schema";
import { eq, inArray, and, count } from "drizzle-orm";

export async function getDiscoverySummary(matterId: string): Promise<{
  visibleSetCount: number;
  openSetCount: number;
  rfpRequestCount: number;
}> {
  const visibleStatuses = ["sent_to_client", "in_progress", "submitted"] as const;
  const openStatuses = ["sent_to_client", "in_progress"] as const;

  const [visibleResult, openResult, rfpResult] = await Promise.all([
    db
      .select({ value: count() })
      .from(discoverySets)
      .where(
        and(
          eq(discoverySets.matterId, matterId),
          inArray(discoverySets.status, [...visibleStatuses])
        )
      ),
    db
      .select({ value: count() })
      .from(discoverySets)
      .where(
        and(
          eq(discoverySets.matterId, matterId),
          inArray(discoverySets.status, [...openStatuses])
        )
      ),
    db
      .select({ value: count() })
      .from(rfpRequests)
      .innerJoin(rfpMatters, eq(rfpRequests.rfpMatterId, rfpMatters.id))
      .where(
        and(
          eq(rfpMatters.matterId, matterId),
          eq(rfpRequests.track, "rfp_served"),
          eq(rfpRequests.status, "incomplete")
        )
      ),
  ]);

  return {
    visibleSetCount: Number(visibleResult[0]?.value ?? 0),
    openSetCount: Number(openResult[0]?.value ?? 0),
    rfpRequestCount: Number(rfpResult[0]?.value ?? 0),
  };
}
