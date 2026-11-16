import { NextRequest, NextResponse } from "next/server";
import { pool } from "@/lib/db";
import { requireDiscoveryApi } from "@/lib/discovery/api-auth";
import { isUuid, markFirmReviewDone } from "@/lib/discovery/firm-review";
import { getMatterClient } from "@/lib/discovery/matter-client";
import { emailStaff, staffSetUrl } from "@/lib/discovery/notify-staff";

/**
 * POST /api/matters/[id]/discovery/[setId]/review-done
 * "Firm review done" (any active staff or the agent). Only on a submitted
 * questions_to_client set (409 otherwise). The matter flag becomes
 * "Erin reviewed: attorney review" and the recipients (Patrick) are emailed.
 * Idempotent: a second call keeps the first stamp and sends no email.
 * Returns { firmReviewDoneAt, alreadyDone }.
 */
export async function POST(
  _request: NextRequest,
  { params }: { params: Promise<{ id: string; setId: string }> },
) {
  const gate = await requireDiscoveryApi();
  if ("response" in gate) return gate.response;
  const { id: matterId, setId } = await params;
  if (!isUuid(matterId) || !isUuid(setId)) {
    return NextResponse.json({ error: "Discovery set not found" }, { status: 404 });
  }

  const r = await markFirmReviewDone(pool, { matterId, setId, actor: gate.actorLabel });
  if (!r.ok) return NextResponse.json({ error: r.error }, { status: r.status });

  if (!r.already) {
    const client = await getMatterClient(matterId);
    const { rows } = await pool.query(
      `SELECT m.internal_number, ds.document_title, ds.source_filename
         FROM matters m JOIN discovery_sets ds ON ds.matter_id = m.id WHERE ds.id = $1`,
      [setId],
    );
    const clientName = client?.fullName || "Unknown client";
    const matterNumber = rows[0]?.internal_number || matterId;
    await emailStaff(
      matterId,
      `Firm review done: ${clientName}, ${matterNumber}`,
      `Firm review is done on ${clientName}'s discovery answers` +
        ` (${rows[0]?.document_title || rows[0]?.source_filename || "discovery set"}).` +
        ` Ready for attorney review.\n\nSet: ${staffSetUrl(matterId, setId)}`,
      "discovery.firm_review_done",
    );
  }
  return NextResponse.json({ firmReviewDoneAt: r.at.toISOString(), alreadyDone: r.already });
}
