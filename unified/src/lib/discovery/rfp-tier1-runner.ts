/**
 * Tier 1 job runner.
 *
 * Entry point called by the Tier 1 trigger routes (Phase 1 staff route
 * `/api/staff/discovery/rfp-received/requests/[id]/trigger-tier1` and
 * Phase 2 canonical route `/api/discovery/tier1-run`).
 *
 * Behavior:
 *   1. Write a `processed/tier1-stub.json` sentinel (atomic) — kept for
 *      observability and Phase-1 E2E compatibility. The pipeline replaces
 *      the real outputs (tier1-extract.json + tier1-summary.md) without
 *      touching the stub.
 *   2. If the pipeline is enabled (env `DISCOVERY_TIER1_PIPELINE_DISABLED`
 *      unset), fire-and-forget `runTier1Pipeline()`. On completion the
 *      pipeline updates `rfp_tier1_jobs.status` to `complete`,
 *      `privilege_review_pending`, or `error` accordingly. The caller
 *      returns immediately after the stub write.
 *
 * E2E safety: playwright sets `DISCOVERY_TIER1_PIPELINE_DISABLED=1` in the
 * test webServer env, so the pipeline does not fire in the test run and
 * E2E assertions (stub exists, job=queued right after POST) still hold.
 */

import { promises as fs } from "fs";
import { join, dirname } from "path";
import { randomUUID } from "crypto";
import { eq } from "drizzle-orm";
import { db } from "@/lib/db";
import { rfpMatters, rfpRequests, rfpTier1Jobs } from "@/lib/schema";
import type { Track } from "./rfp-types";
import { runTier1Pipeline } from "./pipeline";

export interface EnqueueTier1Args {
  jobId: string;
  rfpRequestId: string;
  storagePath: string;
  triggeredBy: string;
}

async function writeStub(storagePath: string, args: EnqueueTier1Args): Promise<void> {
  const processedDir = join(storagePath, "processed");
  const stubPath = join(processedDir, "tier1-stub.json");
  const payload = {
    status: "queued",
    job_id: args.jobId,
    rfp_request_id: args.rfpRequestId,
    triggered_by: args.triggeredBy,
    triggered_at: new Date().toISOString(),
    note:
      "Tier 1 pipeline has been enqueued. Real output (tier1-extract.json + tier1-summary.md) " +
      "will be written when the pipeline finishes. This stub is retained for observability.",
  };
  try {
    await fs.mkdir(processedDir, { recursive: true });
    const tmp = join(dirname(stubPath), `.tier1-stub.json.tmp.${randomUUID()}`);
    await fs.writeFile(tmp, JSON.stringify(payload, null, 2), "utf-8");
    await fs.rename(tmp, stubPath);
  } catch (err) {
    console.warn(
      `[rfp-tier1-runner] failed to write tier1-stub.json at ${stubPath}: ${(err as Error).message}`,
    );
  }
}

/**
 * Load the request + matter context needed by the pipeline. Separate so
 * routes can call this if they want to preview context without triggering.
 */
async function loadPipelineContext(rfpRequestId: string): Promise<{
  requestIdLabel: string;
  track: Track;
  storagePath: string;
  requestText: string | null;
  matterName: string;
  preamble: string | null;
} | null> {
  const reqRows = await db
    .select()
    .from(rfpRequests)
    .where(eq(rfpRequests.id, rfpRequestId))
    .limit(1);
  if (reqRows.length === 0) return null;
  const r = reqRows[0];

  const matterRows = await db
    .select()
    .from(rfpMatters)
    .where(eq(rfpMatters.id, r.rfpMatterId))
    .limit(1);
  const m = matterRows[0] ?? null;

  const preambleJson = m?.preamble as Record<string, unknown> | null | undefined;
  const preamble =
    preambleJson && typeof preambleJson === "object"
      ? ((preambleJson[r.track] as string | null | undefined) ?? null)
      : null;

  return {
    requestIdLabel: r.requestId,
    track: r.track as Track,
    storagePath: r.storagePath,
    requestText: r.requestText,
    matterName: m?.caseName ?? "(unknown matter)",
    preamble,
  };
}

async function updateJobStatus(
  jobId: string,
  status: string,
  errorMessage?: string,
  resultSummary?: Record<string, unknown>,
): Promise<void> {
  try {
    const patch: Record<string, unknown> = { status };
    if (status === "running") {
      patch.startedAt = new Date();
    }
    if (status === "complete" || status === "error" || status === "privilege_review_pending") {
      patch.completedAt = new Date();
    }
    if (errorMessage) patch.error = errorMessage;
    if (resultSummary) patch.resultSummary = resultSummary;
    await db.update(rfpTier1Jobs).set(patch).where(eq(rfpTier1Jobs.id, jobId));
  } catch (err) {
    console.error(
      `[rfp-tier1-runner] failed to update job ${jobId} to ${status}: ${(err as Error).message}`,
    );
  }
}

async function runPipelineAsync(args: EnqueueTier1Args): Promise<void> {
  await updateJobStatus(args.jobId, "running");
  try {
    const ctx = await loadPipelineContext(args.rfpRequestId);
    if (!ctx) {
      await updateJobStatus(args.jobId, "error", "request not found");
      return;
    }
    const result = await runTier1Pipeline({
      requestDir: ctx.storagePath,
      requestId: ctx.requestIdLabel,
      track: ctx.track,
      matterName: ctx.matterName,
      preamble: ctx.preamble,
      requestText: ctx.requestText,
    });
    const terminalStatus = result.hasPrivilegeFlag ? "privilege_review_pending" : "complete";
    await updateJobStatus(args.jobId, terminalStatus, undefined, {
      filesProcessed: result.filesProcessed,
      filesWithErrors: result.filesWithErrors,
      hasPrivilegeFlag: result.hasPrivilegeFlag,
      extractPath: result.extractPath,
      summaryPath: result.summaryPath,
    });
    console.log(
      `[rfp-tier1-runner] job ${args.jobId} → ${terminalStatus}. files=${result.filesProcessed} errors=${result.filesWithErrors} privilege=${result.hasPrivilegeFlag}`,
    );
  } catch (err) {
    const msg = (err as Error).message;
    console.error(`[rfp-tier1-runner] pipeline threw for job ${args.jobId}: ${msg}`);
    await updateJobStatus(args.jobId, "error", msg);
  }
}

/**
 * Enqueue a Tier 1 job.
 *
 * Phase 2: writes stub for observability, then (unless pipeline disabled via
 * env) fires runTier1Pipeline async. Returns immediately after the stub
 * write — pipeline status is tracked in the rfp_tier1_jobs row.
 */
export async function enqueueTier1Job(args: EnqueueTier1Args): Promise<void> {
  console.log(
    `[rfp-tier1-runner] enqueue — jobId=${args.jobId} request=${args.rfpRequestId} path=${args.storagePath} by=${args.triggeredBy}`,
  );
  await writeStub(args.storagePath, args);

  if (process.env.DISCOVERY_TIER1_PIPELINE_DISABLED === "1") {
    console.log(
      `[rfp-tier1-runner] pipeline disabled (DISCOVERY_TIER1_PIPELINE_DISABLED=1) — job ${args.jobId} stays queued`,
    );
    return;
  }

  // Fire and forget. Failure is caught inside runPipelineAsync and written
  // to the job row; we don't await it so the HTTP caller returns fast.
  void runPipelineAsync(args);
}
