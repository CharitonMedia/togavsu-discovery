import { requireDiscoveryApi } from "@/lib/discovery/api-auth";
import { NextRequest, NextResponse } from "next/server";
import { db } from "@/lib/db";
import { discoverySets } from "@/lib/schema";
import { and, eq, isNull } from "drizzle-orm";

/**
 * POST /api/matters/[id]/discovery/[setId]/served
 * "Mark response served": the firm served its response on the other side.
 * Only once the client has submitted (client_submitted_at set, 409 otherwise).
 * Opens the portal's "Supplement this answer" (Missouri Rule 56.01(e)).
 * Idempotent: an already-served set keeps its first stamp.
 * Returns { responseServedAt, responseServedBy, alreadyServed }.
 */
export async function POST(
  _request: NextRequest,
  { params }: { params: Promise<{ id: string; setId: string }> },
) {
  const gate = await requireDiscoveryApi();
  if ("response" in gate) return gate.response;
  const { id: matterId, setId } = await params;

  const [set] = await db
    .select({
      matterId: discoverySets.matterId,
      status: discoverySets.status,
      clientSubmittedAt: discoverySets.clientSubmittedAt,
      responseServedAt: discoverySets.responseServedAt,
      responseServedBy: discoverySets.responseServedBy,
    })
    .from(discoverySets)
    .where(eq(discoverySets.id, setId));
  if (!set || set.matterId !== matterId) {
    return NextResponse.json({ error: "Discovery set not found" }, { status: 404 });
  }
  if (set.responseServedAt) {
    return NextResponse.json({
      responseServedAt: set.responseServedAt.toISOString(),
      responseServedBy: set.responseServedBy,
      alreadyServed: true,
    });
  }
  // Submitted-at, not status: Stage 4 moves an approved set on to `ready`.
  if (!set.clientSubmittedAt) {
    return NextResponse.json(
      { error: `Mark served only after the client submits (status is "${set.status}")` },
      { status: 409 },
    );
  }

  const now = new Date();
  await db
    .update(discoverySets)
    .set({ responseServedAt: now, responseServedBy: gate.actorLabel, updatedAt: now })
    .where(and(eq(discoverySets.id, setId), isNull(discoverySets.responseServedAt)));

  return NextResponse.json({
    responseServedAt: now.toISOString(),
    responseServedBy: gate.actorLabel,
    alreadyServed: false,
  });
}
