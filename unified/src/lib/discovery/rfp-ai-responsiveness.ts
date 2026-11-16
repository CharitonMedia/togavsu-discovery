/**
 * AI responsiveness check for client-uploaded RFP production documents —
 * PROCESSING-SPEC §4.3, TASK-rfp-civil-phase2.md §C5.
 *
 * Replaces the Phase 1 keyword-overlap heuristic with a single Opus call per
 * file (routed through `callModelJson`, Max subscription — no SDK). Runs at
 * upload time on the client-facing Track A flow so the client sees an
 * immediate verdict; the same assessment is copied into manifest.json on
 * confirm.
 *
 * Out of scope: privilege flagging. Privilege_flag logic stays in the Tier 1
 * specialist agents (see agents/shared.ts) — do NOT duplicate it here.
 */

import { callModelJson } from "./model-provider";
import type { DocType } from "./rfp-types";

export type ResponsivenessAssessment =
  | "responsive"
  | "partially_responsive"
  | "non_responsive"
  | "scope_flag"
  | "unknown";

export interface CheckResponsivenessArgs {
  filename: string;
  mimeType: string;
  /** Optional buffer; used only to extract first ~500 words if firstWords not supplied. */
  fileBuffer?: Buffer;
  /** Preferred path. When set, skip any buffer extraction. */
  firstWords?: string;
  /** Optional classifier output. Empty list is acceptable. */
  docTypes?: DocType[];
  requestText: string | null | undefined;
}

export interface ResponsivenessResult {
  assessment: ResponsivenessAssessment;
  notes: string;
  checkedAt: string;
}

export type ResponsivenessAiCaller = (args: {
  systemPrompt: string;
  userPrompt: string;
}) => Promise<unknown>;

export const defaultResponsivenessCaller: ResponsivenessAiCaller = (args) =>
  callModelJson<unknown>(
    {
      systemPrompt: args.systemPrompt,
      userPrompt: args.userPrompt,
      model: "opus",
      purpose: "rfp.responsiveness",
      timeoutMs: 180_000,
    },
    (data) => data,
  );

const VALID_ASSESSMENTS: ReadonlySet<ResponsivenessAssessment> = new Set<
  ResponsivenessAssessment
>(["responsive", "partially_responsive", "non_responsive", "scope_flag"]);

const SYSTEM_PROMPT =
  "You are an AI assistant for a Missouri family law firm. A client is producing a document in " +
  "response to a specific discovery request. Given the request text, the file's doc_type tag(s), " +
  "and the first ~500 words of extracted text, assess whether the file responds to the request.\n\n" +
  "Responsiveness scale:\n" +
  "- responsive: document squarely answers the request\n" +
  "- partially_responsive: relevant but covers more or less than asked\n" +
  "- non_responsive: does not answer the request\n" +
  "- scope_flag: produced but falls outside stated time period or subject matter — note it, do not discard\n\n" +
  'Respond with ONLY JSON in this exact shape: {"assessment": "responsive|partially_responsive|non_responsive|scope_flag", "notes": "one sentence explanation"}. ' +
  "No markdown, no prose outside the JSON object.";

async function extractFromBuffer(buffer: Buffer, mimeType: string): Promise<string> {
  const mt = mimeType.toLowerCase();
  try {
    if (mt.startsWith("text/")) {
      return buffer.toString("utf-8").slice(0, 8000);
    }
    if (mt.includes("word") || mt.includes("officedocument.wordprocessing") || mt.endsWith("docx")) {
      const mammoth = await import("mammoth");
      const { value } = await mammoth.extractRawText({ buffer });
      return value;
    }
  } catch {
    /* fall through to empty */
  }
  // PDFs need pdftotext on disk; caller should supply firstWords for PDFs.
  return "";
}

function buildUserPrompt(
  args: CheckResponsivenessArgs,
  firstWords: string,
  requestText: string,
): string {
  const trimmed = firstWords.split(/\s+/).slice(0, 500).join(" ").trim();
  return (
    `<request>${requestText}</request>\n` +
    `<file>\n` +
    `  <filename>${args.filename}</filename>\n` +
    `  <mime>${args.mimeType}</mime>\n` +
    `  <doc_types>${(args.docTypes ?? []).join(", ") || "(not yet classified)"}</doc_types>\n` +
    `  <text>\n${trimmed === "" ? "(no extractable text — assess from filename + doc_types alone)" : trimmed}\n  </text>\n` +
    `</file>`
  );
}

export async function checkResponsiveness(
  args: CheckResponsivenessArgs,
  caller: ResponsivenessAiCaller = defaultResponsivenessCaller,
): Promise<ResponsivenessResult> {
  const checkedAt = new Date().toISOString();
  const requestText = (args.requestText ?? "").trim();

  if (!requestText) {
    return {
      assessment: "unknown",
      notes: "No request text available — staff will assess responsiveness on review.",
      checkedAt,
    };
  }

  // E2E / rollout gate: when the Tier 1 pipeline is disabled we also skip the
  // upload-time responsiveness AI call. Keeps E2E fast and avoids burning
  // Max-subscription tokens on live traffic until Patrick flips the flag.
  if (process.env.DISCOVERY_TIER1_PIPELINE_DISABLED === "1") {
    return {
      assessment: "unknown",
      notes:
        "AI responsiveness pending — staff will assess on firm review (pipeline gate is active).",
      checkedAt,
    };
  }

  let firstWords = args.firstWords ?? "";
  if (!firstWords && args.fileBuffer) {
    firstWords = await extractFromBuffer(args.fileBuffer, args.mimeType);
  }

  const userPrompt = buildUserPrompt(args, firstWords, requestText);

  let raw: unknown;
  try {
    raw = await caller({ systemPrompt: SYSTEM_PROMPT, userPrompt });
  } catch (err) {
    return {
      assessment: "unknown",
      notes: `AI responsiveness call failed: ${(err as Error).message}`,
      checkedAt,
    };
  }

  if (!raw || typeof raw !== "object" || Array.isArray(raw)) {
    return {
      assessment: "unknown",
      notes: "AI response was not a JSON object — staff will review.",
      checkedAt,
    };
  }

  const obj = raw as Record<string, unknown>;
  const a = obj.assessment;
  if (typeof a !== "string" || !VALID_ASSESSMENTS.has(a as ResponsivenessAssessment)) {
    return {
      assessment: "unknown",
      notes: `AI returned unrecognized assessment (${String(a)}) — staff will review.`,
      checkedAt,
    };
  }

  const rawNotes = obj.notes;
  const notes =
    typeof rawNotes === "string" && rawNotes.trim().length > 0
      ? rawNotes.trim()
      : "(no notes returned)";

  return {
    assessment: a as ResponsivenessAssessment,
    notes,
    checkedAt,
  };
}
