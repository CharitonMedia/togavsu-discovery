import { requireDiscoveryApi } from "@/lib/discovery/api-auth";
import { NextRequest, NextResponse } from "next/server";
import { eq } from "drizzle-orm";
import { db } from "@/lib/db";
import { rfpRequests, rfpTier1Jobs } from "@/lib/schema";
import { setStatus } from "@/lib/discovery/rfp-manifest";
import { enqueueTier1Job } from "@/lib/discovery/rfp-tier1-runner";

/**
 * POST /api/discovery/rfp-received/requests/[requestId]/trigger-tier1
 * Enqueues a Tier 1 job for a received-track request.
 * Phase 1: stub — writes placeholder, marks statuses, no actual processing.
 * Phase 2 TODO: see docs/DISCOVERY-PROCESSING-SPEC.md.
 */
export async function POST(
  _request: NextRequest,
  { params }: { params: Promise<{ requestId: string }> },
) {
  const gate = await requireDiscoveryApi();
  if ("response" in gate) return gate.response;
  const role = gate.role;

  const { requestId } = await params;

  const rows = await db
    .select()
    .from(rfpRequests)
    .where(eq(rfpRequests.id, requestId))
    .limit(1);
  if (rows.length === 0) {
    return NextResponse.json({ error: "Request not found" }, { status: 404 });
  }
  const req = rows[0];
  if (req.track !== "rfp_received" && req.track !== "rogs_received") {
    return NextResponse.json(
      { error: `Tier 1 trigger requires received-track request (found ${req.track})` },
      { status: 400 },
    );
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
        `[staff/rfp-received/trigger-tier1] could not update manifest status: ${(err as Error).message}`,
      );
    }

    await enqueueTier1Job({
      jobId,
      rfpRequestId: req.id,
      storagePath: req.storagePath,
      triggeredBy,
    });

    return NextResponse.json({ ok: true, jobId });
  } catch (err) {
    console.error("[staff/rfp-received/trigger-tier1] error:", err);
    return NextResponse.json(
      { error: (err as Error).message || "Internal error" },
      { status: 500 },
    );
  }
}
