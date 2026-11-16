/**
 * Idempotent storage provisioning for the civil RFP discovery module.
 *
 * v3 port (PRD-discovery-port.md P0-4): provisioning targets the canonical
 * matter-folder store (/mnt/storage/clients/<internal_number>/Discovery/...),
 * keyed by the live v3 matter (matters.id uuid + internal_number). The legacy
 * MyCase folder mirror is gone (MyCase terminated 2026-06-01); the manifest /
 * matter-index / privilege-log files remain as indexes only — the documents
 * table plus the matter folder is the system of record.
 *
 * Design notes:
 * - Lookups short-circuit when a matter or request row already exists (idempotence).
 * - All file writes are atomic (tmp + rename) via the matter-index / manifest /
 *   privilege-log helpers.
 * - Unit tests do not touch the real store; API routes exercise these
 *   functions against real infrastructure.
 */

import { promises as fs } from "fs";
import { join } from "path";
import { and, eq } from "drizzle-orm";
import { db } from "@/lib/db";
import { rfpMatters, rfpRequests } from "@/lib/schema";
import { ensureMatterFolder } from "@/lib/matter-folder";
import {
  DISCOVERY_SUBDIR,
  ALL_TRACK_DIRS,
  buildRequestDirName,
  matterRootPath,
  requestRootPath,
  trackSubfolders,
} from "./rfp-paths";
import type { RequestKind, Track } from "./rfp-types";
import {
  initMatterIndex,
  writeMatterIndex,
  appendRequestToIndex,
  readMatterIndex,
} from "./rfp-matter-index";
import { initManifest, writeManifest } from "./rfp-manifest";
import { initPrivilegeLog, writePrivilegeLog, readPrivilegeLog } from "./rfp-privilege-log";

// ---------------------------------------------------------------------------
// Matter provisioning
// ---------------------------------------------------------------------------

export interface ProvisionMatterArgs {
  /** Live v3 matter id (matters.id). Required: the matter is the identity. */
  matterId: string;
  /** matters.internal_number — keys the canonical matter folder. */
  internalNumber: string;
  clientName: string;
  caseName: string;
}

export interface ProvisionMatterResult {
  rfpMatterId: string;
  storageRootPath: string;
  created: boolean;
}

export async function provisionMatterIfNeeded(
  args: ProvisionMatterArgs,
): Promise<ProvisionMatterResult> {
  // 1. Idempotence check (one rfp_matter per matter)
  const existing = await db
    .select()
    .from(rfpMatters)
    .where(eq(rfpMatters.matterId, args.matterId))
    .limit(1);

  if (existing.length > 0) {
    return {
      rfpMatterId: existing[0].id,
      storageRootPath: existing[0].storageRootPath,
      created: false,
    };
  }

  // 2. Build storage tree under the canonical matter folder
  await ensureMatterFolder(args.internalNumber);
  const storageRootPath = matterRootPath({ internalNumber: args.internalNumber });

  await fs.mkdir(storageRootPath, { recursive: true });
  for (const trackDir of ALL_TRACK_DIRS) {
    await fs.mkdir(join(storageRootPath, trackDir), { recursive: true });
  }

  // Initial matter-index.json + privilege-log.json (we pass a placeholder
  // matter_id for the privilege log; it is updated to the real rfp_matters.id
  // after insert below via writePrivilegeLog).
  const provisionedAt = new Date().toISOString();
  const matterIndex = initMatterIndex({
    matterId: args.matterId,
    internalNumber: args.internalNumber,
    clientName: args.clientName,
    caseName: args.caseName,
    provisionedAt,
  });
  await writeMatterIndex(storageRootPath, matterIndex);

  const seedLog = initPrivilegeLog({
    matterId: args.matterId,
    clientName: args.clientName,
    caseName: args.caseName,
  });
  await writePrivilegeLog(storageRootPath, seedLog);

  // 3. Insert DB row
  const inserted = await db
    .insert(rfpMatters)
    .values({
      matterId: args.matterId,
      clientName: args.clientName,
      caseName: args.caseName,
      storageRootPath,
    })
    .returning({ id: rfpMatters.id });

  const rfpMatterId = inserted[0].id;

  // Update privilege-log.matter_id to the rfp_matters UUID now that we have it.
  try {
    const log = await readPrivilegeLog(storageRootPath, {
      matterId: rfpMatterId,
      clientName: args.clientName,
      caseName: args.caseName,
    });
    log.matter_id = rfpMatterId;
    await writePrivilegeLog(storageRootPath, log);
  } catch (err) {
    console.warn(
      `[rfp-provisioning] could not rewrite privilege-log matter_id: ${(err as Error).message}`,
    );
  }

  return { rfpMatterId, storageRootPath, created: true };
}

// ---------------------------------------------------------------------------
// Request provisioning
// ---------------------------------------------------------------------------

export interface ProvisionRequestArgs {
  rfpMatterId: string;
  track: Track;
  requestKind: RequestKind;
  requestNumber: string | number;
  requestSuffix?: string | null;
  requestText?: string | null;
}

export interface ProvisionRequestResult {
  rfpRequestId: string;
  storagePath: string;
  created: boolean;
}

export async function provisionRequestIfNeeded(
  args: ProvisionRequestArgs,
): Promise<ProvisionRequestResult> {
  const requestDir = buildRequestDirName({
    kind: args.requestKind,
    number: args.requestNumber,
    suffix: args.requestSuffix ?? null,
  });

  // 1. Idempotence check (matter + request_id + track must be unique)
  const existing = await db
    .select()
    .from(rfpRequests)
    .where(
      and(
        eq(rfpRequests.rfpMatterId, args.rfpMatterId),
        eq(rfpRequests.requestId, requestDir),
        eq(rfpRequests.track, args.track),
      ),
    )
    .limit(1);

  if (existing.length > 0) {
    return {
      rfpRequestId: existing[0].id,
      storagePath: existing[0].storagePath,
      created: false,
    };
  }

  // 2. Look up the matter row so we know the storage root
  const matterRows = await db
    .select()
    .from(rfpMatters)
    .where(eq(rfpMatters.id, args.rfpMatterId))
    .limit(1);
  if (matterRows.length === 0) {
    throw new Error(`provisionRequestIfNeeded: rfp_matter ${args.rfpMatterId} not found`);
  }
  const matter = matterRows[0];

  const storagePath = requestRootPath({
    matterRoot: matter.storageRootPath,
    track: args.track,
    requestDir,
  });

  // 3. Build the request's directory tree
  await fs.mkdir(storagePath, { recursive: true });
  for (const sub of trackSubfolders(args.track)) {
    await fs.mkdir(join(storagePath, sub), { recursive: true });
  }

  // Seed manifest.json
  const manifest = initManifest({
    requestId: requestDir,
    track: args.track,
    requestText: args.requestText ?? null,
  });
  await writeManifest(storagePath, manifest);

  // 4. Insert DB row
  const inserted = await db
    .insert(rfpRequests)
    .values({
      rfpMatterId: args.rfpMatterId,
      requestId: requestDir,
      track: args.track,
      requestText: args.requestText ?? null,
      storagePath,
    })
    .returning({ id: rfpRequests.id });

  const rfpRequestId = inserted[0].id;

  // 5. Append to _matter-index.json (best-effort — index should exist from
  // matter provisioning, but we tolerate absence by initializing it).
  try {
    const idx = await readMatterIndex(matter.storageRootPath);
    if (!idx) {
      await writeMatterIndex(
        matter.storageRootPath,
        initMatterIndex({
          matterId: matter.matterId,
          internalNumber: null,
          clientName: matter.clientName,
          caseName: matter.caseName,
        }),
      );
    }
    await appendRequestToIndex(matter.storageRootPath, {
      track: args.track,
      requestId: requestDir,
    });
  } catch (err) {
    console.warn(
      `[rfp-provisioning] matter-index append failed: ${(err as Error).message}`,
    );
  }

  return { rfpRequestId, storagePath, created: true };
}

// Re-export for API-route convenience.
export { DISCOVERY_SUBDIR };
