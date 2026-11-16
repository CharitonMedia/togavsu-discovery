/**
 * Tier 2 pipeline wrapper — TASK-rfp-civil-tier2.md §C2.
 *
 * Coordinates job-row lifecycle and the aggregate-and-write call. Fired
 * fire-and-forget from the /api/discovery/tier2-run route so the HTTP
 * caller returns immediately with a jobId; status is polled via the
 * job row.
 */

import { eq, and, inArray } from "drizzle-orm";
import { db } from "@/lib/db";
import { rfpMatters, rfpRequests, rfpTier1Jobs, rfpTier2Jobs } from "@/lib/schema";
import { aggregateAndWriteTier2, TIER2_SUMMARY_FILENAME } from "./tier2-output";
import { join } from "path";

export interface RunTier2Args {
  jobId: string;
  rfpMatterId: string;
}

/**
 * Return true if the matter has at least one rfp_received request whose
 * most recent tier1 job is `complete`. This is the gate for the "Run Tier 2
 * Analysis" button and also a server-side check in the trigger route.
 */
export async function matterHasCompleteTier1Request(rfpMatterId: string): Promise<boolean> {
  const receivedRequests = await db
    .select({ id: rfpRequests.id })
    .from(rfpRequests)
    .where(
      and(
        eq(rfpRequests.rfpMatterId, rfpMatterId),
        eq(rfpRequests.track, "rfp_received"),
      ),
    );
  if (receivedRequests.length === 0) return false;

  const requestIds = receivedRequests.map((r) => r.id);
  const completeJobs = await db
    .select({ id: rfpTier1Jobs.id })
    .from(rfpTier1Jobs)
    .where(
      and(
        inArray(rfpTier1Jobs.rfpRequestId, requestIds),
        eq(rfpTier1Jobs.status, "complete"),
      ),
    )
    .limit(1);
  return completeJobs.length > 0;
}

async function updateJobStatus(
  jobId: string,
  patch: {
    status?: "queued" | "running" | "done" | "failed";
    error?: string;
    tier2SummaryPath?: string;
    resultSummary?: Record<string, unknown>;
    completedAt?: Date;
  },
): Promise<void> {
  try {
    // eslint-disable-next-line @typescript-eslint/no-explicit-any
    const updates: any = {};
    if (patch.status) updates.status = patch.status;
    if (patch.error !== undefined) updates.error = patch.error;
    if (patch.tier2SummaryPath !== undefined)
      updates.tier2SummaryPath = patch.tier2SummaryPath;
    if (patch.resultSummary !== undefined) updates.resultSummary = patch.resultSummary;
    if (patch.completedAt !== undefined) updates.completedAt = patch.completedAt;
    await db.update(rfpTier2Jobs).set(updates).where(eq(rfpTier2Jobs.id, jobId));
  } catch (err) {
    console.error(
      `[tier2-pipeline] failed to update job ${jobId}: ${(err as Error).message}`,
    );
  }
}

/**
 * Run Tier 2 aggregation for a matter and persist the job outcome.
 * Never throws; failures are written to the job row's `error` column.
 */
export async function runTier2Pipeline(args: RunTier2Args): Promise<void> {
  await updateJobStatus(args.jobId, { status: "running" });

  try {
    const matterRows = await db
      .select()
      .from(rfpMatters)
      .where(eq(rfpMatters.id, args.rfpMatterId))
      .limit(1);
    if (matterRows.length === 0) {
      await updateJobStatus(args.jobId, {
        status: "failed",
        error: "matter not found",
        completedAt: new Date(),
      });
      return;
    }
    const m = matterRows[0];

    const result = await aggregateAndWriteTier2({
      matterRoot: m.storageRootPath,
      matter: {
        matter_id: m.matterId,
        client_name: m.clientName,
        case_name: m.caseName,
      },
    });

    await updateJobStatus(args.jobId, {
      status: "done",
      tier2SummaryPath: join(m.storageRootPath, TIER2_SUMMARY_FILENAME),
      resultSummary: {
        extractCount: result.extractCount,
        eventCount: result.eventCount,
        gapCount: result.gapCount,
        financialPicturePath: result.paths.financialPicturePath,
        timelinePath: result.paths.timelinePath,
        flagsPath: result.paths.flagsPath,
        summaryPath: result.paths.summaryPath,
      },
      completedAt: new Date(),
    });

    console.log(
      `[tier2-pipeline] job ${args.jobId} done. extracts=${result.extractCount} events=${result.eventCount} gaps=${result.gapCount}`,
    );
  } catch (err) {
    const msg = (err as Error).message || String(err);
    console.error(`[tier2-pipeline] job ${args.jobId} failed: ${msg}`);
    await updateJobStatus(args.jobId, {
      status: "failed",
      error: msg,
      completedAt: new Date(),
    });
  }
}

export interface EnqueueTier2Args {
  jobId: string;
  rfpMatterId: string;
  /**
   * If true, skip firing the pipeline. Used by E2E so the test can assert
   * the 202/queued state without racing an async aggregation.
   */
  disabled?: boolean;
}

export async function enqueueTier2Job(args: EnqueueTier2Args): Promise<void> {
  console.log(
    `[tier2-pipeline] enqueue — jobId=${args.jobId} matter=${args.rfpMatterId} disabled=${!!args.disabled}`,
  );
  if (args.disabled || process.env.DISCOVERY_TIER2_PIPELINE_DISABLED === "1") {
    return;
  }
  // Fire-and-forget; errors are caught inside runTier2Pipeline and written
  // to the job row.
  void runTier2Pipeline({ jobId: args.jobId, rfpMatterId: args.rfpMatterId });
}
