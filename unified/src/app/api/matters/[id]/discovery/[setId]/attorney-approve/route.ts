import { NextRequest, NextResponse } from "next/server";
import { pool } from "@/lib/db";
import { requireDiscoveryApi } from "@/lib/discovery/api-auth";
import { approveSet, isUuid } from "@/lib/discovery/firm-review";

/**
 * POST /api/matters/[id]/discovery/[setId]/attorney-approve
 * "Attorney approved": role attorney only (the agent token acts as attorney; 403
 * otherwise). Only after "Firm review done" (409 otherwise). Clears the matter
 * flag and moves the set to `ready` (the client still sees it read-only and can
 * supplement once served). Idempotent.
 * Returns { attorneyApprovedAt, alreadyApproved, status: "ready" }.
 */
export async function POST(
  _request: NextRequest,
  { params }: { params: Promise<{ id: string; setId: string }> },
) {
  const gate = await requireDiscoveryApi();
  if ("response" in gate) return gate.response;
  if (gate.role !== "attorney") {
    return NextResponse.json({ error: "Only an attorney can approve" }, { status: 403 });
  }
  const { id: matterId, setId } = await params;
  if (!isUuid(matterId) || !isUuid(setId)) {
    return NextResponse.json({ error: "Discovery set not found" }, { status: 404 });
  }

  const r = await approveSet(pool, { matterId, setId, actor: gate.actorLabel });
  if (!r.ok) return NextResponse.json({ error: r.error }, { status: r.status });
  return NextResponse.json({ attorneyApprovedAt: r.at.toISOString(), alreadyApproved: r.already, status: "ready" });
}
