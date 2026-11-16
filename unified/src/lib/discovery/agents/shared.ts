/**
 * Shared scaffolding for Tier 1 specialist agents — PROCESSING-SPEC §4.2.
 *
 * Each track (financial, income, asset-liability, communications, evidence,
 * medical, documents) exports a `TrackSpec` plus a thin runner that calls
 * `runTrackAgent` here. This module owns:
 *   - Prompt construction (system + per-file user prompt)
 *   - Opus call via `callModelJson` (Max subscription — see C1 log)
 *   - Defensive response parsing (never throws; degrades gracefully)
 *   - Privilege containment: served-track-only; on non-served tracks the
 *     parser ignores any privilege field the model emits.
 */

import { callModelJson } from "../model-provider";
import type { DocType, PrivilegeBasis, Track } from "../rfp-types";

export type ResponsivenessValue =
  | "responsive"
  | "partially_responsive"
  | "non_responsive"
  | "scope_flag";

/** Tracks whose files are OUR client's production; only these may be privilege-flagged. */
export function isServedTrack(track: Track): boolean {
  return track === "rfp_served" || track === "rogs_served";
}

export interface AgentFileInput {
  filename: string;
  filePath: string;
  sidecarPath: string | null;
  docTypes: DocType[];
  firstWords: string;
  fileType: string;
}

export interface AgentContext {
  requestText: string | null;
  preamble: string | null;
  track: Track;
  matterName: string | null;
}

export interface AgentResponsiveness {
  assessment: ResponsivenessValue;
  notes: string | null;
}

export interface AgentPrivilege {
  flagged: boolean;
  basis: PrivilegeBasis | null;
  notes: string | null;
}

export interface AgentFileResult {
  filename: string;
  agent: string;
  extraction: Record<string, unknown>;
  responsiveness: AgentResponsiveness;
  privilege: AgentPrivilege | null; // null on non-served tracks (never settable)
  raw_response: unknown;
  errors: string[];
}

export interface AgentResult {
  track: string;
  files: AgentFileResult[];
}

export interface TrackSpec {
  name: string;
  docTypes: ReadonlySet<DocType>;
  /** Human-readable list of extraction targets, inlined into the system prompt. */
  extractionInstructions: string;
  /**
   * JSON-shaped example of the full response (extraction fields + responsiveness +
   * privilege). Stringified and inlined into the system prompt.
   */
  extractionExampleSchema: string;
}

const VALID_RESPONSIVENESS: ReadonlySet<ResponsivenessValue> = new Set<ResponsivenessValue>([
  "responsive",
  "partially_responsive",
  "non_responsive",
  "scope_flag",
]);

const VALID_PRIVILEGE_BASES: ReadonlySet<PrivilegeBasis> = new Set<PrivilegeBasis>([
  "Attorney-Client Communication",
  "Attorney Work Product",
  "Joint Defense Privilege",
  "Other",
]);

function buildSystemPrompt(spec: TrackSpec, ctx: AgentContext): string {
  const privilegeGuidance = isServedTrack(ctx.track)
    ? "This file is part of OUR client's production. If the content reasonably appears privileged, set `privilege.flagged: true` with basis ∈ {Attorney-Client Communication, Attorney Work Product, Joint Defense Privilege, Other}. Patrick alone reviews privilege flags — do not attempt to self-resolve."
    : "This file is part of the OPPOSING party's production. NEVER flag it for privilege — set `privilege: null` or omit the field entirely. Privilege assertions only apply to our own production.";

  return (
    `You are a legal document analyst for a Missouri family law firm on the ${spec.name} specialist track.\n\n` +
    `Task: extract the fields below, then assess responsiveness to the specific discovery request.\n\n` +
    `Extraction targets:\n${spec.extractionInstructions}\n\n` +
    `Responsiveness scale:\n` +
    `- responsive: document falls squarely within the request\n` +
    `- partially_responsive: relevant but covers more or less than requested\n` +
    `- non_responsive: does not answer the request\n` +
    `- scope_flag: produced but falls outside stated time period or subject matter\n\n` +
    `Privilege:\n${privilegeGuidance}\n\n` +
    `Respond with ONLY JSON — no markdown, no prose, no preamble — in this exact shape:\n` +
    spec.extractionExampleSchema
  );
}

function buildUserPrompt(file: AgentFileInput, ctx: AgentContext): string {
  const wordLimit = 1500;
  const words = file.firstWords.split(/\s+/).slice(0, wordLimit).join(" ");
  const text = words.trim() === "" ? "(no extracted text — use filename / file type)" : words;
  return (
    `<matter>${ctx.matterName ?? "(unspecified)"}</matter>\n` +
    `<preamble>${ctx.preamble ?? "(none provided)"}</preamble>\n` +
    `<request>${ctx.requestText ?? "(empty)"}</request>\n\n` +
    `<file>\n` +
    `  <filename>${file.filename}</filename>\n` +
    `  <type>${file.fileType}</type>\n` +
    `  <doc_types>${file.docTypes.join(", ")}</doc_types>\n` +
    `  <text>\n${text}\n  </text>\n` +
    `</file>`
  );
}

/**
 * Parse model output. Never throws. Degrades:
 *   - non-object → empty extraction, non_responsive with note
 *   - missing responsiveness → non_responsive with note
 *   - invalid responsiveness value → non_responsive with note
 *   - privilege field on a non-served track → ignored, privilege=null
 *   - flagged=true but invalid basis → not flagged (basis must be in taxonomy)
 */
function parseAgentResponse(
  raw: unknown,
  allowPrivilegeFlag: boolean,
): Pick<AgentFileResult, "extraction" | "responsiveness" | "privilege" | "errors"> {
  const errors: string[] = [];

  if (!raw || typeof raw !== "object" || Array.isArray(raw)) {
    return {
      extraction: {},
      responsiveness: {
        assessment: "non_responsive",
        notes: "agent response not a JSON object; defaulted to non_responsive",
      },
      privilege: allowPrivilegeFlag ? { flagged: false, basis: null, notes: null } : null,
      errors: ["agent response was not a JSON object"],
    };
  }

  const obj = raw as Record<string, unknown>;

  const extraction: Record<string, unknown> = {};
  for (const [k, v] of Object.entries(obj)) {
    if (k === "responsiveness" || k === "privilege") continue;
    extraction[k] = v;
  }

  let responsiveness: AgentResponsiveness = {
    assessment: "non_responsive",
    notes: "agent did not return a responsiveness block",
  };
  const respRaw = obj.responsiveness;
  if (respRaw && typeof respRaw === "object" && !Array.isArray(respRaw)) {
    const r = respRaw as Record<string, unknown>;
    const assessment = typeof r.assessment === "string" ? r.assessment : null;
    if (assessment && VALID_RESPONSIVENESS.has(assessment as ResponsivenessValue)) {
      responsiveness = {
        assessment: assessment as ResponsivenessValue,
        notes: typeof r.notes === "string" ? r.notes : null,
      };
    } else {
      errors.push(`unknown responsiveness value: ${String(assessment)}`);
    }
  }

  let privilege: AgentPrivilege | null = null;
  if (allowPrivilegeFlag) {
    privilege = { flagged: false, basis: null, notes: null };
    const privRaw = obj.privilege;
    if (privRaw && typeof privRaw === "object" && !Array.isArray(privRaw)) {
      const p = privRaw as Record<string, unknown>;
      if (p.flagged === true) {
        const basis = typeof p.basis === "string" ? p.basis : null;
        if (basis && VALID_PRIVILEGE_BASES.has(basis as PrivilegeBasis)) {
          privilege = {
            flagged: true,
            basis: basis as PrivilegeBasis,
            notes: typeof p.notes === "string" ? p.notes : null,
          };
        } else {
          errors.push(`invalid privilege basis: ${String(basis)}; ignored`);
        }
      }
    }
  }
  // On non-served tracks we silently drop any privilege field — containment by construction.

  return { extraction, responsiveness, privilege, errors };
}

export type AgentAiCaller = (args: {
  systemPrompt: string;
  userPrompt: string;
}) => Promise<unknown>;

export const defaultAgentCaller: AgentAiCaller = (args) =>
  callModelJson<unknown>(
    {
      systemPrompt: args.systemPrompt,
      userPrompt: args.userPrompt,
      model: "opus",
      purpose: "rfp.agents",
      timeoutMs: 300_000,
    },
    (data) => data,
  );

export async function runTrackAgent(
  spec: TrackSpec,
  files: AgentFileInput[],
  ctx: AgentContext,
  caller: AgentAiCaller = defaultAgentCaller,
): Promise<AgentResult> {
  const systemPrompt = buildSystemPrompt(spec, ctx);
  const allowPrivilege = isServedTrack(ctx.track);
  const results: AgentFileResult[] = [];

  for (const file of files) {
    let raw: unknown = null;
    let callErr: string | null = null;
    try {
      raw = await caller({ systemPrompt, userPrompt: buildUserPrompt(file, ctx) });
    } catch (err) {
      callErr = (err as Error).message;
    }

    if (callErr !== null) {
      results.push({
        filename: file.filename,
        agent: spec.name,
        extraction: {},
        responsiveness: {
          assessment: "non_responsive",
          notes: `agent call failed: ${callErr}`,
        },
        privilege: allowPrivilege ? { flagged: false, basis: null, notes: null } : null,
        raw_response: null,
        errors: [`agent call failed: ${callErr}`],
      });
      continue;
    }

    const parsed = parseAgentResponse(raw, allowPrivilege);
    results.push({
      filename: file.filename,
      agent: spec.name,
      extraction: parsed.extraction,
      responsiveness: parsed.responsiveness,
      privilege: parsed.privilege,
      raw_response: raw,
      errors: parsed.errors,
    });
  }

  return { track: spec.name, files: results };
}

/** Select files whose doc_types intersect this track's doc_types. */
export function filesForTrack(
  spec: TrackSpec,
  allFiles: AgentFileInput[],
): AgentFileInput[] {
  return allFiles.filter((f) => f.docTypes.some((t) => spec.docTypes.has(t)));
}
