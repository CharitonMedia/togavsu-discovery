import { requireDiscoveryApi } from "@/lib/discovery/api-auth";
import { NextResponse } from "next/server";
import { db } from "@/lib/db";
import { discoverySets, matters } from "@/lib/schema";
import { desc, eq } from "drizzle-orm";

/**
 * GET /api/discovery
 * All discovery sets across matters, newest first — feeds the /discovery
 * index page. (The legacy index built sets from MyCase document browsing;
 * in v3 sets are created by uploading on the matter, so the index is a list.)
 * Staff/attorney auth required.
 */
export async function GET() {
  const gate = await requireDiscoveryApi();
  if ("response" in gate) return gate.response;
  const role = gate.role;

  const rows = await db
    .select({
      id: discoverySets.id,
      matterId: discoverySets.matterId,
      matterName: matters.name,
      internalNumber: matters.internalNumber,
      setType: discoverySets.setType,
      status: discoverySets.status,
      sourceFilename: discoverySets.sourceFilename,
      documentTitle: discoverySets.documentTitle,
      discoveryType: discoverySets.discoveryType,
      servingParty: discoverySets.servingParty,
      responseDeadline: discoverySets.responseDeadline,
      createdAt: discoverySets.createdAt,
      updatedAt: discoverySets.updatedAt,
    })
    .from(discoverySets)
    .innerJoin(matters, eq(matters.id, discoverySets.matterId))
    .orderBy(desc(discoverySets.createdAt))
    .limit(500);

  return NextResponse.json({ sets: rows });
}
