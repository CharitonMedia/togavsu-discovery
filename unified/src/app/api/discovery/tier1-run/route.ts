/**
 * POST /api/discovery/tier1-run
 *
 * Phase 2 canonical Tier 1 trigger (TASK-rfp-civil-phase2.md §C4). Staff
 * clicks "Run AI Analysis" on a request folder → frontend POSTs here.
 * Phase 1's `/api/discovery/rfp-received/requests/[id]/trigger-tier1`
 * remains operational (unchanged UI wiring, same E2E coverage); this route
 * exists as the stable programmatic entry.
 *
 * Body: { rfpRequestId: string }
 *
 * Behavior (mirrors the Phase 1 staff route):
 *   - Auth: staff | attorney role required
 *   - Request must exist, track must be rfp_received or rogs_received
 *   - Request status must be past client-confirmed (this is a staff-side
 *     trigger; Phase 1 checks that the track is received and that's the
 *     operative gate for this module — served-track Tier 1 is out of scope)
 *   - No job currently running for the request (409 if one is)
 *   - Insert rfp_tier1_jobs with status='queued'
 *   - Flip rfp_requests.status to 'tier1-running'
 *   - Write manifest status='firm-review'
 *   - enqueueTier1Job — writes tier1-stub.json and fires the pipeline
 *     async (unless env DISCOVERY_TIER1_PIPELINE_DISABLED=1)
 *
 * Returns 202 Accepted with { jobId }. Pipeline status is polled via the
 * existing GET routes; the route returns immediately.
 */

import { NextRequest, NextResponse } from "next/server";
import { desc, eq } from "drizzle-orm";
import { requireDiscoveryApi } from "@/lib/discovery/api-auth";
import { db } from "@/lib/db";
import { rfpRequests, rfpTier1Jobs } from "@/lib/schema";
import { setStatus } from "@/lib/discovery/rfp-manifest";
import { enqueueTier1Job } from "@/lib/discovery/rfp-tier1-runner";

interface TriggerBody {
  rfpRequestId?: string;
}

export async function POST(request: NextRequest) {
  const gate = await requireDiscoveryApi();
  if ("response" in gate) return gate.response;
  const role = gate.role;

  let body: TriggerBody;
  try {
    body = (await request.json()) as TriggerBody;
  } catch {
    return NextResponse.json({ error: "Invalid JSON body" }, { status: 400 });
  }
  const rfpRequestId = body.rfpRequestId;
  if (typeof rfpRequestId !== "string" || rfpRequestId.length === 0) {
    return NextResponse.json(
      { error: "rfpRequestId (string) is required" },
      { status: 400 },
    );
  }

  const rows = await db
    .select()
    .from(rfpRequests)
    .where(eq(rfpRequests.id, rfpRequestId))
    .limit(1);
  if (rows.length === 0) {
    return NextResponse.json({ error: "Request not found" }, { status: 404 });
  }
  const req = rows[0];
  if (req.track !== "rfp_received" && req.track !== "rogs_received") {
    return NextResponse.json(
      {
        error: `Tier 1 trigger requires received-track request (found track=${req.track})`,
      },
      { status: 400 },
    );
  }

  const latestJob = await db
    .select()
    .from(rfpTier1Jobs)
    .where(eq(rfpTier1Jobs.rfpRequestId, req.id))
    .orderBy(desc(rfpTier1Jobs.triggeredAt))
    .limit(1);
  if (latestJob.length > 0) {
    const s = latestJob[0].status;
    if (s === "queued" || s === "running") {
      return NextResponse.json(
        { error: `A Tier 1 job is already ${s} for this request`, jobId: latestJob[0].id },
        { status: 409 },
      );
    }
  }

  const triggeredBy = gate.staff?.email || gate.staff?.name || gate.actorLabel;

  try {
    const inserted = await db
      .insert(rfpTier1Jobs)
      .values({
        rfpRequestId: req.id,
        status: "queued",
        triggeredBy,
        triggeredAt: new Date(),
      })
      .returning({ id: rfpTier1Jobs.id });
    const jobId = inserted[0].id;

    await db
      .update(rfpRequests)
      .set({ status: "tier1-running", lastUpdated: new Date() })
      .where(eq(rfpRequests.id, req.id));

    try {
      await setStatus(req.storagePath, "firm-review");
    } catch (err) {
      console.warn(
        `[discovery/tier1-run] could not update manifest status: ${(err as Error).message}`,
      );
    }

    await enqueueTier1Job({
      jobId,
      rfpRequestId: req.id,
      storagePath: req.storagePath,
      triggeredBy,
    });

    return NextResponse.json({ ok: true, jobId }, { status: 202 });
  } catch (err) {
    console.error("[discovery/tier1-run] error:", err);
    return NextResponse.json(
      { error: (err as Error).message || "Internal error" },
      { status: 500 },
    );
  }
}
