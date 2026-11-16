import { NextResponse } from "next/server";
import { and, desc, eq, inArray } from "drizzle-orm";
import { db } from "@/db";
import { discoverySets, matterParties } from "@/db/schema";
import { getAuthedClient } from "@/lib/discovery/rfp-portal-auth";
import { CLIENT_VISIBLE_STATUSES, clientSetShape } from "@/lib/discovery/set-portal-auth";

/**
 * GET /api/portal/discovery/sets
 * All discovery sets visible to the authenticated client across their
 * matters (matter_parties role "client"). Staff-gated: only sets a staff
 * member has released (sent_to_client and later) appear.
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

  const roles = await db
    .select({ matterId: matterParties.matterId })
    .from(matterParties)
    .where(and(eq(matterParties.contactId, contactId), eq(matterParties.role, "client")));

  if (roles.length === 0) return NextResponse.json({ sets: [] });

  const sets = await db
    .select()
    .from(discoverySets)
    .where(
      and(
        inArray(discoverySets.matterId, roles.map((r) => r.matterId)),
        inArray(discoverySets.status, CLIENT_VISIBLE_STATUSES),
      ),
    )
    .orderBy(desc(discoverySets.createdAt));

  return NextResponse.json({ sets: sets.map(clientSetShape) });
}
