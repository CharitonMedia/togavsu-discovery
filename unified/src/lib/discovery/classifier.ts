/**
 * Tier 1 Classifier Agent — PROCESSING-SPEC §4.1.
 *
 * Reads filename, file type, and the first ~500 words of a file's text (either
 * direct extraction or the OCR sidecar). Calls the Opus model via
 * `callModelJson` and returns one or more doc_type tags from the 21-value
 * taxonomy, a confidence level, and optional notes.
 *
 * On any error — API failure, unparseable JSON, empty array, all-invalid
 * tags — returns the `unknown` fallback. Never throws.
 */

import { callModelJson } from "./model-provider";
import type { DocType, ClassifierConfidence } from "./rfp-types";

/**
 * 21-tag taxonomy (PROCESSING-SPEC §4.1). Kept as a runtime Set here so we
 * can defensively filter model output; the compile-time union lives in
 * rfp-types.ts.
 */
const TAXONOMY: ReadonlySet<DocType> = new Set<DocType>([
  "bank_statement",
  "credit_card_statement",
  "paystub",
  "tax_return",
  "retirement_plan",
  "insurance_policy",
  "loan_document",
  "appraisal",
  "financial_statement",
  "correspondence",
  "text_messages",
  "social_media",
  "photo",
  "video",
  "audio",
  "medical_record",
  "pharmacy_record",
  "medical_authorization",
  "legal_document",
  "receipt",
  "unknown",
]);

export interface ClassifyFileArgs {
  filename: string;
  fileType: string;   // mime type or extension — passed through to the model
  firstWords: string; // first ~500 words of extracted text or OCR sidecar
}

export interface ClassifierResult {
  docTypes: DocType[];
  confidence: ClassifierConfidence;
  notes: string | null;
}

/**
 * Pluggable AI caller. Default implementation routes through
 * `callModelJson` (Max-subscription CLI). Tests inject a stub.
 */
export type ClassifyAiCaller = (args: {
  systemPrompt: string;
  userPrompt: string;
}) => Promise<unknown>;

export const defaultClassifyCaller: ClassifyAiCaller = (args) =>
  callModelJson<unknown>(
    {
      systemPrompt: args.systemPrompt,
      userPrompt: args.userPrompt,
      model: "opus",
      purpose: "rfp.classifier",
      timeoutMs: 180_000,
    },
    (data) => data,
  );

const SYSTEM_PROMPT =
  "You are a legal document classifier for a Missouri family law firm. " +
  "Assign one or more doc_type tags to the file from this exact taxonomy (use the tag strings verbatim):\n" +
  "bank_statement | credit_card_statement | paystub | tax_return | retirement_plan | insurance_policy | " +
  "loan_document | appraisal | financial_statement | correspondence | text_messages | social_media | " +
  "photo | video | audio | medical_record | pharmacy_record | medical_authorization | " +
  "legal_document | receipt | unknown\n\n" +
  'Respond ONLY with JSON in this exact shape: {"doc_types": ["tag1", "tag2"], "confidence": "high|medium|low", "notes": "optional short explanation"}. ' +
  'A file may receive multiple tags. Use "unknown" only when the content does not fit any other tag.';

function buildUserPrompt(args: ClassifyFileArgs): string {
  const wordLimit = 500;
  const words = args.firstWords.split(/\s+/).slice(0, wordLimit).join(" ");
  return (
    `Filename: ${args.filename}\n` +
    `File type: ${args.fileType}\n\n` +
    `First ${wordLimit} words of extracted text:\n` +
    (words.trim() === "" ? "(no extractable text — classify from filename and file type alone)" : words)
  );
}

function fallbackUnknown(reason: string): ClassifierResult {
  return { docTypes: ["unknown"], confidence: "low", notes: reason };
}

function parseResponse(raw: unknown): ClassifierResult {
  if (!raw || typeof raw !== "object" || Array.isArray(raw)) {
    return fallbackUnknown("classifier response was not a JSON object");
  }
  const obj = raw as Record<string, unknown>;

  const rawTags = obj.doc_types;
  if (!Array.isArray(rawTags)) {
    return fallbackUnknown("classifier response missing doc_types array");
  }

  const valid: DocType[] = [];
  for (const tag of rawTags) {
    if (typeof tag === "string" && TAXONOMY.has(tag as DocType)) {
      if (!valid.includes(tag as DocType)) valid.push(tag as DocType);
    }
  }
  if (valid.length === 0) {
    return fallbackUnknown("classifier response contained no valid taxonomy tags");
  }

  const conf = obj.confidence;
  const confidence: ClassifierConfidence =
    conf === "high" || conf === "medium" || conf === "low" ? conf : "low";

  const rawNotes = obj.notes;
  const notes =
    typeof rawNotes === "string" && rawNotes.trim().length > 0 ? rawNotes.trim() : null;

  return { docTypes: valid, confidence, notes };
}

export async function classifyFile(
  args: ClassifyFileArgs,
  caller: ClassifyAiCaller = defaultClassifyCaller,
): Promise<ClassifierResult> {
  let raw: unknown;
  try {
    raw = await caller({
      systemPrompt: SYSTEM_PROMPT,
      userPrompt: buildUserPrompt(args),
    });
  } catch (err) {
    return fallbackUnknown(`classifier call failed: ${(err as Error).message}`);
  }
  return parseResponse(raw);
}
