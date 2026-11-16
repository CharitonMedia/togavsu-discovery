/**
 * Inference settings vocabulary (PRD-rogs-rfp-discovery stage 0 item 2, BUG-033).
 *
 * The one list of providers and purposes. model-provider resolves against it,
 * the settings API validates against it, and the Settings → Inference page
 * renders from it. No server imports here: the client page bundles this file.
 */

export const INFERENCE_PROVIDERS = ["openai", "xai"] as const;
export type ProviderName = (typeof INFERENCE_PROVIDERS)[number];

export const INFERENCE_PURPOSE_GROUPS = [
  {
    label: "Discovery",
    purposes: [
      "discovery.parse",
      "discovery.metadata",
      "discovery.questions",
      "discovery.validate",
      "discovery.inventory",
      "discovery.people",
      "discovery.sufficiency",
      "discovery.consistency",
      "discovery.candor",
    ],
  },
  { label: "Meeting prep", purposes: ["meeting_prep"] },
  { label: "RFP received", purposes: ["rfp.classifier", "rfp.agents", "rfp.responsiveness"] },
  { label: "Email filing", purposes: ["email.sol_matcher"] },
] as const;

export type InferencePurpose = (typeof INFERENCE_PURPOSE_GROUPS)[number]["purposes"][number];

export const INFERENCE_PURPOSES: readonly InferencePurpose[] = INFERENCE_PURPOSE_GROUPS.flatMap(
  (g) => g.purposes,
);

export interface InferenceTarget {
  provider: ProviderName;
  model: string;
}

/** Shape of firm_settings.inference. Blank/missing override = use primary. */
export interface InferenceConfig {
  primary: InferenceTarget | null;
  secondary: InferenceTarget | null;
  overrides: Partial<Record<InferencePurpose, string>>;
}

export const EMPTY_INFERENCE: InferenceConfig = { primary: null, secondary: null, overrides: {} };

const MODEL_ID = /^[A-Za-z0-9][A-Za-z0-9._\-/]{0,99}$/;

export function isProvider(v: unknown): v is ProviderName {
  return typeof v === "string" && (INFERENCE_PROVIDERS as readonly string[]).includes(v);
}

export function isPurpose(v: unknown): v is InferencePurpose {
  return typeof v === "string" && (INFERENCE_PURPOSES as readonly string[]).includes(v);
}

export function isModelId(v: unknown): v is string {
  return typeof v === "string" && MODEL_ID.test(v);
}

/** "provider:model" string or {provider, model} object → target; null when unusable. */
export function parseTarget(v: unknown): InferenceTarget | null {
  let provider: unknown;
  let model: unknown;
  if (typeof v === "string") {
    const i = v.indexOf(":");
    if (i < 0) return null;
    provider = v.slice(0, i).trim();
    model = v.slice(i + 1).trim();
  } else if (v && typeof v === "object") {
    ({ provider, model } = v as { provider?: unknown; model?: unknown });
  } else {
    return null;
  }
  return isProvider(provider) && isModelId(model) ? { provider, model } : null;
}

export function formatTarget(t: InferenceTarget | null): string {
  return t ? `${t.provider}:${t.model}` : "";
}

/** Tolerant read of the stored jsonb: anything malformed degrades to "not set". */
export function normalizeInference(v: unknown): InferenceConfig {
  if (!v || typeof v !== "object") return { ...EMPTY_INFERENCE, overrides: {} };
  const o = v as { primary?: unknown; secondary?: unknown; overrides?: unknown };
  const overrides: InferenceConfig["overrides"] = {};
  if (o.overrides && typeof o.overrides === "object") {
    for (const [k, val] of Object.entries(o.overrides as Record<string, unknown>)) {
      const t = parseTarget(val);
      if (isPurpose(k) && t) overrides[k] = formatTarget(t);
    }
  }
  return { primary: parseTarget(o.primary), secondary: parseTarget(o.secondary), overrides };
}
