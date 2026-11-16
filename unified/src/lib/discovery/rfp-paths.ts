/**
 * Path helpers and slug sanitization for the civil RFP discovery module.
 *
 * v3 port (PRD-discovery-port.md P0-4): all paths live under the canonical
 * matter-folder store on Render-1 — /mnt/storage/clients/<internal_number>/
 * (env MATTER_FILES_ROOT, resolved via src/lib/matter-folder.ts). The RFP
 * subtree for a matter is <matter folder>/Discovery/<Track>/<REQ-NNN>/.
 * The legacy NAS root (/mnt/nlf925/Discovery) and the MyCase-id-based
 * client/matter directory naming are gone: the matter folder, keyed to
 * matters.internal_number, is the root. The documents table plus the matter
 * folder is the system of record; manifest/index files under it are indexes.
 */

import { join } from "path";
import { matterFilesRoot } from "@/lib/matter-folder";
import type { RequestKind, Track } from "./rfp-types";

/** Name of the discovery subtree inside a matter's canonical folder. */
export const DISCOVERY_SUBDIR = "Discovery";

/**
 * Sanitize a string for use as a filesystem path segment.
 * - Replaces whitespace with hyphens
 * - Strips characters not in [A-Za-z0-9_.-]
 * - Collapses consecutive hyphens and dots
 * - Trims leading/trailing hyphens and dots
 * - Never returns an empty string (falls back to "unnamed")
 */
export function sanitizeForFilesystem(s: string): string {
  if (!s) return "unnamed";
  let out = s.trim().replace(/\s+/g, "-");
  out = out.replace(/[^A-Za-z0-9_.-]/g, "");
  out = out.replace(/-+/g, "-");
  out = out.replace(/\.+/g, ".");
  out = out.replace(/^[-.]+/, "").replace(/[-.]+$/, "");
  return out.length > 0 ? out : "unnamed";
}

export interface RequestDirArgs {
  kind: RequestKind;
  /** Request number as string or number. Purely numeric values are zero-padded to 3. */
  number: string | number;
  /** Optional letter suffix (e.g. "A") appended verbatim. */
  suffix?: string | null;
}

/**
 * Build a request directory name like RFP-001, RFP-001A, ROG-012.
 * - Purely numeric input is zero-padded to 3 digits.
 * - Non-numeric input (already lettered, e.g. "1A" or "001B") is preserved;
 *   its numeric leading portion is zero-padded if shorter than 3 digits.
 */
export function buildRequestDirName(args: RequestDirArgs): string {
  const raw = String(args.number).trim();
  const suffix = (args.suffix ?? "").trim();

  let numericPart = "";
  let letteredPart = "";

  const match = raw.match(/^(\d+)([A-Za-z]*)$/);
  if (match) {
    numericPart = match[1].padStart(3, "0");
    letteredPart = match[2] || "";
  } else {
    // Fallback: preserve as-is, sanitized
    numericPart = sanitizeForFilesystem(raw);
  }

  return `${args.kind}-${numericPart}${letteredPart}${suffix}`;
}

export interface MatterRootArgs {
  /** matters.internal_number, e.g. "2026-CIV-4543". Keys the matter folder. */
  internalNumber: string;
}

/** Absolute path of the matter's Discovery subtree under the matter folder. */
export function matterRootPath(args: MatterRootArgs): string {
  return join(matterFilesRoot(), args.internalNumber, DISCOVERY_SUBDIR);
}

const TRACK_TO_DIR: Record<Track, string> = {
  rfp_served: "RFP-Served",
  rfp_received: "RFP-Received",
  rogs_served: "Rogs-Served",
  rogs_received: "Rogs-Received",
};

/** Directory name for a given track (e.g. "RFP-Served"). */
export function trackDirName(track: Track): string {
  return TRACK_TO_DIR[track];
}

export interface RequestRootArgs {
  matterRoot: string;
  track: Track;
  requestDir: string;
}

/** Absolute path for a specific request directory under its track. */
export function requestRootPath(args: RequestRootArgs): string {
  return join(args.matterRoot, trackDirName(args.track), args.requestDir);
}

/**
 * Subfolders that must exist inside a request directory.
 * Served tracks (client produces documents) use uploads/reviewed/withheld.
 * Received tracks (we receive opposing party's production) use raw/sorted/processed.
 */
export function trackSubfolders(track: Track): string[] {
  if (track === "rfp_served" || track === "rogs_served") {
    return ["uploads", "reviewed", "withheld"];
  }
  return ["raw", "sorted", "processed"];
}

/** All track directory names (for matter-level provisioning). */
export const ALL_TRACK_DIRS: string[] = Object.values(TRACK_TO_DIR);
export const ALL_TRACKS: Track[] = ["rfp_served", "rfp_received", "rogs_served", "rogs_received"];
