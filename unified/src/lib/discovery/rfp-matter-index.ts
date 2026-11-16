/**
 * Read/write/update `_matter-index.json` at the matter root.
 * Spec: docs/DISCOVERY-STORAGE-SPEC.md §9.
 */

import { promises as fs } from "fs";
import { join, dirname } from "path";
import { randomUUID } from "crypto";
import type { MatterIndex, MatterIndexRequestRef, ManifestStatus, Track } from "./rfp-types";

const MATTER_INDEX_FILENAME = "_matter-index.json";

function matterIndexPath(storageRootPath: string): string {
  return join(storageRootPath, MATTER_INDEX_FILENAME);
}

function nowIso(): string {
  return new Date().toISOString();
}

export interface InitMatterIndexArgs {
  /** Live v3 matter id (matters.id uuid). */
  matterId: string;
  /** matters.internal_number; null when rebuilding an index without it. */
  internalNumber: string | null;
  clientName: string;
  caseName: string;
  provisionedAt?: string;
}

/** Returns a well-formed new MatterIndex with all track arrays empty. */
export function initMatterIndex(args: InitMatterIndexArgs): MatterIndex {
  const ts = args.provisionedAt ?? nowIso();
  return {
    matter_id: args.matterId,
    internal_number: args.internalNumber,
    client_name: args.clientName,
    case_name: args.caseName,
    provisioned_at: ts,
    preamble: {
      rfp_served: null,
      rfp_received: null,
      rogs_served: null,
      rogs_received: null,
    },
    numbering_notes: {},
    rfp_served: [],
    rfp_received: [],
    rogs_served: [],
    rogs_received: [],
    privilege_log_entries: 0,
    last_updated: ts,
  };
}

/** Read matter index from the matter folder. Returns null if missing. */
export async function readMatterIndex(storageRootPath: string): Promise<MatterIndex | null> {
  try {
    const raw = await fs.readFile(matterIndexPath(storageRootPath), "utf-8");
    return JSON.parse(raw) as MatterIndex;
  } catch (err) {
    if ((err as NodeJS.ErrnoException).code === "ENOENT") return null;
    throw err;
  }
}

/** Atomic write (tmp file + rename). Sets last_updated to now. */
export async function writeMatterIndex(storageRootPath: string, index: MatterIndex): Promise<void> {
  const updated: MatterIndex = { ...index, last_updated: nowIso() };
  const target = matterIndexPath(storageRootPath);
  const tmp = join(dirname(target), `.${MATTER_INDEX_FILENAME}.tmp.${randomUUID()}`);
  await fs.mkdir(dirname(target), { recursive: true });
  await fs.writeFile(tmp, JSON.stringify(updated, null, 2), "utf-8");
  await fs.rename(tmp, target);
}

export interface AppendRequestArgs {
  track: Track;
  requestId: string;
  activatedAt?: string;
  status?: ManifestStatus | string;
}

/** Append a new request entry to the appropriate track array. No-op if already present. */
export async function appendRequestToIndex(
  storageRootPath: string,
  args: AppendRequestArgs,
): Promise<void> {
  const index = await readMatterIndex(storageRootPath);
  if (!index) {
    throw new Error(`Matter index not found at ${storageRootPath}; cannot append request`);
  }
  const ref: MatterIndexRequestRef = {
    request_id: args.requestId,
    status: args.status ?? "incomplete",
    activated_at: args.activatedAt ?? nowIso(),
  };
  const bucket = index[args.track];
  if (bucket.some((r) => r.request_id === args.requestId)) return;
  bucket.push(ref);
  await writeMatterIndex(storageRootPath, index);
}

/** Bump privilege_log_entries by 1. */
export async function incrementPrivilegeLogCount(storageRootPath: string): Promise<void> {
  const index = await readMatterIndex(storageRootPath);
  if (!index) {
    throw new Error(`Matter index not found at ${storageRootPath}; cannot increment privilege count`);
  }
  index.privilege_log_entries = (index.privilege_log_entries ?? 0) + 1;
  await writeMatterIndex(storageRootPath, index);
}

/** Set the preamble text for a given track. */
export async function updatePreamble(
  storageRootPath: string,
  args: { track: Track; text: string | null },
): Promise<void> {
  const index = await readMatterIndex(storageRootPath);
  if (!index) {
    throw new Error(`Matter index not found at ${storageRootPath}; cannot update preamble`);
  }
  index.preamble[args.track] = args.text;
  await writeMatterIndex(storageRootPath, index);
}
