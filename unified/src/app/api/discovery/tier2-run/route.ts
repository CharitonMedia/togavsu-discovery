/**
 * POST /api/discovery/tier2-run — TASK-rfp-civil-tier2.md §C2.
 *
 * Erin or Patrick clicks "Run Tier 2 Analysis" on the matter overview in
 * Track B → frontend POSTs `{ rfpMatterId }` here.
 *
 * Behavior:
 *   - Auth: staff | attorney
 *   - Matter must exist
 *   - Gate: at least one rfp_received request on this matter has a tier1 job
 *     with status=`complete` (Tier 1 is done). 400 if not met.
 *   - 409 if a tier2 job is currently queued or running for this matter.
 *   - Inserts tier2 job with status=`queued`, fires enqueueTier2Job (async).
 *   - Returns 202 { jobId }.
 *
 * GET /api/discovery/tier2-run?rfpMatterId=... returns the latest job row
 * for that matter plus the gate decision. Used by the UI to render state.
 */

import { NextRequest, NextResponse } from "next/server";
import { and, desc, eq } from "drizzle-orm";
import { requireDiscoveryApi } from "@/lib/discovery/api-auth";
import { db } from "@/lib/db";
import { rfpMatters, rfpTier2Jobs } from "@/lib/schema";
import { enqueueTier2Job, matterHasCompleteTier1Request } from "@/lib/discovery/tier2-pipeline";

interface PostBody {
  rfpMatterId?: string;
}

export async function POST(request: NextRequest) {
  const gate = await requireDiscoveryApi();
  if ("response" in gate) return gate.response;
  const role = gate.role;

  let body: PostBody;
  try {
    body = (await request.json()) as PostBody;
  } catch {
    return NextResponse.json({ error: "Invalid JSON body" }, { status: 400 });
  }
  const rfpMatterId = body.rfpMatterId;
  if (typeof rfpMatterId !== "string" || rfpMatterId.length === 0) {
    return NextResponse.json(
      { error: "rfpMatterId (string) is required" },
      { status: 400 },
    );
  }

  const matterRows = await db
    .select()
    .from(rfpMatters)
    .where(eq(rfpMatters.id, rfpMatterId))
    .limit(1);
  if (matterRows.length === 0) {
    return NextResponse.json({ error: "Matter not found" }, { status: 404 });
  }

  const gateOk = await matterHasCompleteTier1Request(rfpMatterId);
  if (!gateOk) {
    return NextResponse.json(
      {
        error:
          "Tier 2 requires at least one RFP-Received request with a completed Tier 1 job on this matter.",
      },
      { status: 400 },
    );
  }

  const latestJob = await db
    .select()
    .from(rfpTier2Jobs)
    .where(eq(rfpTier2Jobs.rfpMatterId, rfpMatterId))
    .orderBy(desc(rfpTier2Jobs.triggeredAt))
    .limit(1);
  if (latestJob.length > 0) {
    const s = latestJob[0].status;
    if (s === "queued" || s === "running") {
      return NextResponse.json(
        { error: `A Tier 2 job is already ${s} for this matter`, jobId: latestJob[0].id },
        { status: 409 },
      );
    }
  }

  const triggeredBy = gate.staff?.email || gate.staff?.name || gate.actorLabel;

  try {
    const inserted = await db
      .insert(rfpTier2Jobs)
      .values({
        rfpMatterId,
        status: "queued",
        triggeredBy,
        triggeredAt: new Date(),
      })
      .returning({ id: rfpTier2Jobs.id });
    const jobId = inserted[0].id;

    await enqueueTier2Job({ jobId, rfpMatterId });

    return NextResponse.json({ ok: true, jobId }, { status: 202 });
  } catch (err) {
    console.error("[discovery/tier2-run] error:", err);
    return NextResponse.json(
      { error: (err as Error).message || "Internal error" },
      { status: 500 },
    );
  }
}

export async function GET(request: NextRequest) {
  const gate = await requireDiscoveryApi();
  if ("response" in gate) return gate.response;
  const role = gate.role;

  const rfpMatterId = request.nextUrl.searchParams.get("rfpMatterId");
  if (!rfpMatterId) {
    return NextResponse.json(
      { error: "rfpMatterId query param is required" },
      { status: 400 },
    );
  }

  const matterRows = await db
    .select()
    .from(rfpMatters)
    .where(eq(rfpMatters.id, rfpMatterId))
    .limit(1);
  if (matterRows.length === 0) {
    return NextResponse.json({ error: "Matter not found" }, { status: 404 });
  }

  const gateOk = await matterHasCompleteTier1Request(rfpMatterId);

  const latestJob = await db
    .select()
    .from(rfpTier2Jobs)
    .where(eq(rfpTier2Jobs.rfpMatterId, rfpMatterId))
    .orderBy(desc(rfpTier2Jobs.triggeredAt))
    .limit(1);

  return NextResponse.json({
    gateOk,
    job: latestJob[0]
      ? {
          id: latestJob[0].id,
          status: latestJob[0].status,
          triggeredAt: latestJob[0].triggeredAt,
          completedAt: latestJob[0].completedAt,
          error: latestJob[0].error,
          tier2SummaryPath: latestJob[0].tier2SummaryPath,
          resultSummary: latestJob[0].resultSummary,
        }
      : null,
  });
}
