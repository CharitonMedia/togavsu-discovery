/**
 * Per-request `manifest.json` CRUD.
 * Spec: docs/DISCOVERY-STORAGE-SPEC.md §8.
 *
 * One manifest per request directory (e.g. RFP-Served/RFP-001/manifest.json).
 * Atomic writes via tmp-file + rename. Callers pass the absolute request
 * directory path.
 */

import { promises as fs } from "fs";
import { join, dirname } from "path";
import { randomUUID } from "crypto";
import type {
  ClassifierConfidence,
  DocType,
  Manifest,
  ManifestStatus,
  ManifestUpload,
  PrivilegeBasis,
  Track,
} from "./rfp-types";

const MANIFEST_FILENAME = "manifest.json";

function manifestPath(requestDir: string): string {
  return join(requestDir, MANIFEST_FILENAME);
}

function nowIso(): string {
  return new Date().toISOString();
}

export interface InitManifestArgs {
  requestId: string;
  track: Track;
  requestText?: string | null;
  preambleRef?: string | null;
}

/** Returns a well-formed empty manifest per spec §8. */
export function initManifest(args: InitManifestArgs): Manifest {
  return {
    request_id: args.requestId,
    track: args.track,
    request_text: args.requestText ?? null,
    preamble_ref: args.preambleRef ?? "_matter-index.json#preamble",
    status: "incomplete",
    uploads: [],
    client_confirmation: {
      confirmed: false,
      confirmed_at: null,
      additional_docs_noted: null,
    },
    firm_review: {
      status: "pending",
      reviewed_by: null,
      reviewed_at: null,
      approved_for_production: false,
    },
    last_updated: nowIso(),
  };
}

export async function readManifest(requestDir: string): Promise<Manifest> {
  const raw = await fs.readFile(manifestPath(requestDir), "utf-8");
  return JSON.parse(raw) as Manifest;
}

/** Atomic write; updates `last_updated`. */
export async function writeManifest(requestDir: string, manifest: Manifest): Promise<void> {
  const updated: Manifest = { ...manifest, last_updated: nowIso() };
  const target = manifestPath(requestDir);
  const tmp = join(dirname(target), `.${MANIFEST_FILENAME}.tmp.${randomUUID()}`);
  await fs.mkdir(dirname(target), { recursive: true });
  await fs.writeFile(tmp, JSON.stringify(updated, null, 2), "utf-8");
  await fs.rename(tmp, target);
}

export async function addUpload(requestDir: string, upload: ManifestUpload): Promise<Manifest> {
  const m = await readManifest(requestDir);
  m.uploads.push(upload);
  await writeManifest(requestDir, m);
  return m;
}

export async function updateUpload(
  requestDir: string,
  filename: string,
  patch: Partial<ManifestUpload>,
): Promise<Manifest> {
  const m = await readManifest(requestDir);
  const idx = m.uploads.findIndex((u) => u.filename === filename);
  if (idx === -1) {
    throw new Error(`updateUpload: upload "${filename}" not found in manifest at ${requestDir}`);
  }
  m.uploads[idx] = { ...m.uploads[idx], ...patch };
  await writeManifest(requestDir, m);
  return m;
}

export async function setClientConfirmation(
  requestDir: string,
  args: { confirmedAt: string; additionalDocsNoted?: string | null },
): Promise<Manifest> {
  const m = await readManifest(requestDir);
  m.client_confirmation = {
    confirmed: true,
    confirmed_at: args.confirmedAt,
    additional_docs_noted: args.additionalDocsNoted ?? null,
  };
  if (m.status === "incomplete") m.status = "client-confirmed";
  await writeManifest(requestDir, m);
  return m;
}

export async function setStatus(requestDir: string, status: ManifestStatus): Promise<Manifest> {
  const m = await readManifest(requestDir);
  m.status = status;
  await writeManifest(requestDir, m);
  return m;
}

export async function setFirmReview(
  requestDir: string,
  args: { reviewedBy: string; reviewedAt: string; approvedForProduction: boolean },
): Promise<Manifest> {
  const m = await readManifest(requestDir);
  m.firm_review = {
    status: args.approvedForProduction ? "approved" : "rejected",
    reviewed_by: args.reviewedBy,
    reviewed_at: args.reviewedAt,
    approved_for_production: args.approvedForProduction,
  };
  if (args.approvedForProduction && m.status !== "produced") m.status = "approved";
  await writeManifest(requestDir, m);
  return m;
}

export interface MarkPrivilegeArgs {
  basis: PrivilegeBasis;
  flaggedBy: string;
  flaggedAt: string;
  notes?: string | null;
}

export async function markPrivilegeFlag(
  requestDir: string,
  filename: string,
  args: MarkPrivilegeArgs,
): Promise<Manifest> {
  const m = await readManifest(requestDir);
  const upload = m.uploads.find((u) => u.filename === filename);
  if (!upload) {
    throw new Error(`markPrivilegeFlag: upload "${filename}" not found in ${requestDir}`);
  }
  upload.privilege_flag = {
    flagged: true,
    basis: args.basis,
    flagged_by: args.flaggedBy,
    flagged_at: args.flaggedAt,
    notes: args.notes ?? null,
    resolved: null,
    resolved_by: null,
    resolved_at: null,
    privilege_log_entry: null,
  };
  await writeManifest(requestDir, m);
  return m;
}

export interface ResolvePrivilegeArgs {
  resolution: "withhold" | "produce";
  resolvedBy: string;
  resolvedAt: string;
  privilegeLogEntry?: number | null;
}

export async function resolvePrivilegeFlag(
  requestDir: string,
  filename: string,
  args: ResolvePrivilegeArgs,
): Promise<Manifest> {
  const m = await readManifest(requestDir);
  const upload = m.uploads.find((u) => u.filename === filename);
  if (!upload) {
    throw new Error(`resolvePrivilegeFlag: upload "${filename}" not found in ${requestDir}`);
  }
  if (!upload.privilege_flag.flagged) {
    throw new Error(
      `resolvePrivilegeFlag: upload "${filename}" is not currently flagged for privilege`,
    );
  }
  upload.privilege_flag = {
    ...upload.privilege_flag,
    resolved: args.resolution,
    resolved_by: args.resolvedBy,
    resolved_at: args.resolvedAt,
    privilege_log_entry: args.privilegeLogEntry ?? null,
  };
  if (args.resolution === "withhold") {
    upload.disposition = "withheld";
  }
  await writeManifest(requestDir, m);
  return m;
}

/**
 * Phase 2 §C1 — OCR gate result persistence.
 */
export interface OcrGateUpdate {
  needsHumanReview: boolean;
  ocrSidecarPath: string | null;
}

export async function setOcrGateResult(
  requestDir: string,
  filename: string,
  update: OcrGateUpdate,
): Promise<Manifest> {
  const m = await readManifest(requestDir);
  const upload = m.uploads.find((u) => u.filename === filename);
  if (!upload) {
    throw new Error(`setOcrGateResult: upload "${filename}" not found in ${requestDir}`);
  }
  upload.needs_human_review = update.needsHumanReview;
  upload.ocr_sidecar_path = update.ocrSidecarPath;
  await writeManifest(requestDir, m);
  return m;
}

/**
 * Phase 2 §C2 — Classifier result persistence.
 * Records doc_types tags, confidence, and notes on a specific upload.
 */
export interface ClassifierUpdate {
  docTypes: DocType[];
  confidence: ClassifierConfidence;
  notes: string | null;
}

export async function setClassifierResult(
  requestDir: string,
  filename: string,
  update: ClassifierUpdate,
): Promise<Manifest> {
  const m = await readManifest(requestDir);
  const upload = m.uploads.find((u) => u.filename === filename);
  if (!upload) {
    throw new Error(`setClassifierResult: upload "${filename}" not found in ${requestDir}`);
  }
  upload.doc_types = update.docTypes;
  upload.classifier_confidence = update.confidence;
  upload.classifier_notes = update.notes;
  await writeManifest(requestDir, m);
  return m;
}
