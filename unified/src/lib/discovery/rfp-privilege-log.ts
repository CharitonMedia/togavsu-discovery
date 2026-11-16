/**
 * Matter-level `privilege-log.json` CRUD.
 * Spec: docs/DISCOVERY-STORAGE-SPEC.md §5.2.
 *
 * One privilege-log.json per matter root. Auto-initialized on first read if
 * missing. Appending an entry also bumps rfp_matters.privilege_log_entries
 * in the portal DB so the API layer can surface counts without touching NAS.
 */

import { promises as fs } from "fs";
import { join, dirname } from "path";
import { randomUUID } from "crypto";
import type { PrivilegeLog } from "./rfp-types";

const PRIVILEGE_LOG_FILENAME = "privilege-log.json";

function privilegeLogPath(storageRootPath: string): string {
  return join(storageRootPath, PRIVILEGE_LOG_FILENAME);
}

function nowIso(): string {
  return new Date().toISOString();
}

export interface InitPrivilegeLogArgs {
  matterId: string;
  clientName: string;
  caseName: string;
}

/** Returns an empty, well-formed privilege log. */
export function initPrivilegeLog(args: InitPrivilegeLogArgs): PrivilegeLog {
  return {
    matter_id: args.matterId,
    client_name: args.clientName,
    case_name: args.caseName,
    last_updated: nowIso(),
    entries: [],
  };
}

/**
 * Read the privilege log. If missing, returns an initialized empty log
 * (does NOT write it — caller/provisioning writes the initial file).
 */
export async function readPrivilegeLog(
  storageRootPath: string,
  seed?: InitPrivilegeLogArgs,
): Promise<PrivilegeLog> {
  try {
    const raw = await fs.readFile(privilegeLogPath(storageRootPath), "utf-8");
    return JSON.parse(raw) as PrivilegeLog;
  } catch (err) {
    if ((err as NodeJS.ErrnoException).code !== "ENOENT") throw err;
    if (!seed) {
      throw new Error(
        `privilege-log.json missing at ${storageRootPath} and no seed provided for initialization`,
      );
    }
    return initPrivilegeLog(seed);
  }
}

/** Atomic write (tmp + rename). Updates last_updated. */
export async function writePrivilegeLog(
  storageRootPath: string,
  log: PrivilegeLog,
): Promise<void> {
  const updated: PrivilegeLog = { ...log, last_updated: nowIso() };
  const target = privilegeLogPath(storageRootPath);
  const tmp = join(dirname(target), `.${PRIVILEGE_LOG_FILENAME}.tmp.${randomUUID()}`);
  await fs.mkdir(dirname(target), { recursive: true });
  await fs.writeFile(tmp, JSON.stringify(updated, null, 2), "utf-8");
  await fs.rename(tmp, target);
}
