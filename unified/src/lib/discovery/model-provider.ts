/**
 * Discovery AI provider module (PRD-discovery-port.md P0-2), now the one AI
 * entry point for the whole PMS (BUG-033, PRD-rogs-rfp-discovery stage 0 item 2).
 *
 * Providers: xAI and OpenAI, both via OpenAI-compatible chat completions.
 *
 * Resolution per call (resolveRoute):
 *   model  = Settings → Inference override for `purpose` → Settings primary →
 *            env (DISCOVERY_AI_PROVIDER + <PROVIDER>_DISCOVERY_MODEL); env only
 *            when the settings hold no primary.
 *   key    = the key saved in Settings for that provider → <PROVIDER>_API_KEY.
 *   backup = Settings secondary (env mode: the other provider when its key is
 *            set). Tried ONCE when the first attempt fails with 401/403, a 5xx,
 *            a network error, a timeout or a missing key. 429 and bad output do
 *            not fail over: the caller's own retry handles those.
 * An explicit `provider` option forces that provider and disables the backup.
 *
 * The legacy `model` sonnet/opus/haiku hint is accepted and ignored.
 */

import { Agent } from "undici";
import { getFirmSecrets, getFirmSettings, openSecret } from "@/lib/firm-settings";
import { INFERENCE_PROVIDERS, parseTarget, type InferenceTarget, type ProviderName } from "./inference-purposes";

export type { ProviderName } from "./inference-purposes";

/**
 * BUG-004: undici defaults BOTH headersTimeout and bodyTimeout to 300_000ms
 * (verified in the copy Node bundles). That sat UNDER meeting-prep's 330_000ms
 * call timeout, and a non-streaming completion sends no response headers until
 * generation finishes, so a slow call died at a transport ceiling nobody
 * configured while the AbortController below never got to fire.
 *
 * This ceiling is deliberately fixed and generous rather than derived from
 * timeoutMs: the real cutoff stays the AbortController, and the dispatcher only
 * needs to get out of its way.
 *
 * It must stay SAFELY above the largest timeoutMs any call site passes. The
 * largest today is process-questions.ts's 600_000; a ceiling merely equal to it
 * would race the AbortController at the same instant and could still lose,
 * which is the exact failure this constant exists to prevent. A test asserts
 * the margin, so a future call site that raises its timeout trips it.
 */
export const AI_DISPATCHER_TIMEOUT_MS = 900_000;

const aiDispatcher = new Agent({
  headersTimeout: AI_DISPATCHER_TIMEOUT_MS,
  bodyTimeout: AI_DISPATCHER_TIMEOUT_MS,
});

export interface ModelCallOptions {
  systemPrompt: string;
  userPrompt: string;
  jsonSchema?: string;
  /** Legacy Claude CLI tier hint; accepted for call-site compatibility, ignored. */
  model?: "sonnet" | "opus" | "haiku";
  timeoutMs?: number;
  /** Force one provider for this call (no backup). Overrides settings and env. */
  provider?: ProviderName;
  /** Settings → Inference purpose id (inference-purposes.ts); picks the model. */
  purpose?: string;
  /** JSON mode WITHOUT appending schema text (for prompts that already spell out the JSON). */
  jsonMode?: boolean;
}

interface ProviderConfig {
  name: ProviderName;
  baseUrl: string;
  apiKey: string | null;
  model: string;
}

/**
 * Purpose-specific env fallbacks, consulted only when Settings hold no override
 * for that purpose. EMAIL_MATCH_MODEL predates Settings (sol-matcher.ts).
 */
function envPurposeTarget(purpose: string | undefined): InferenceTarget | null {
  if (purpose === "email.sol_matcher" && process.env.EMAIL_MATCH_MODEL) {
    return { provider: "openai", model: process.env.EMAIL_MATCH_MODEL };
  }
  return null;
}

function envPrimaryName(): ProviderName {
  return (process.env.DISCOVERY_AI_PROVIDER ?? "xai").toLowerCase() === "openai" ? "openai" : "xai";
}

function envModel(p: ProviderName): string {
  return p === "openai"
    ? (process.env.OPENAI_DISCOVERY_MODEL ?? "gpt-5.5-2026-04-23")
    : (process.env.XAI_DISCOVERY_MODEL ?? "grok-4.3");
}

function envKey(p: ProviderName): string | null {
  return (p === "openai" ? process.env.OPENAI_API_KEY : process.env.XAI_API_KEY) || null;
}

function baseUrl(p: ProviderName): string {
  return p === "openai"
    ? (process.env.OPENAI_BASE_URL ?? "https://api.openai.com/v1")
    : (process.env.XAI_BASE_URL ?? "https://api.x.ai/v1");
}

export type KeyStatus = { keySet: boolean; last4: string | null; envKeySet: boolean };

/** Per provider: is a key saved in Settings (and its last 4), is there an env key. Never the key. */
export async function inferenceKeyStatus(): Promise<Record<ProviderName, KeyStatus>> {
  const secrets = await getFirmSecrets();
  const out = {} as Record<ProviderName, KeyStatus>;
  for (const p of INFERENCE_PROVIDERS) {
    const key = openSecret(secrets[p]);
    out[p] = { keySet: !!key, last4: key ? key.slice(-4) : null, envKeySet: !!envKey(p) };
  }
  return out;
}

/**
 * Where a call for `purpose` goes: the first target and its backup (null when
 * there is none, it has no key, or it is the same target). Never throws; the
 * first target may carry apiKey null, which callOnce turns into an error.
 */
export async function resolveRoute(
  purpose?: string,
  forced?: ProviderName,
): Promise<{ primary: ProviderConfig; secondary: ProviderConfig | null }> {
  const [{ inference }, secrets] = await Promise.all([getFirmSettings(), getFirmSecrets()]);
  const full = (t: InferenceTarget): ProviderConfig => ({
    name: t.provider,
    model: t.model,
    baseUrl: baseUrl(t.provider),
    apiKey: openSecret(secrets[t.provider]) ?? envKey(t.provider),
  });
  const override = purpose ? parseTarget(inference.overrides[purpose as keyof typeof inference.overrides]) : null;
  const chosen = override ?? envPurposeTarget(purpose) ?? inference.primary;

  if (forced) {
    const model = [chosen, inference.secondary].find((t) => t?.provider === forced)?.model ?? envModel(forced);
    return { primary: full({ provider: forced, model }), secondary: null };
  }

  let first: InferenceTarget;
  let backup: InferenceTarget | null;
  if (chosen) {
    first = chosen;
    backup = inference.secondary;
  } else {
    // Settings empty: the env behaviour, backup = the other provider.
    const p = envPrimaryName();
    const other: ProviderName = p === "openai" ? "xai" : "openai";
    first = { provider: p, model: envModel(p) };
    backup = { provider: other, model: envModel(other) };
  }
  const same = backup && backup.provider === first.provider && backup.model === first.model;
  const second = backup && !same ? full(backup) : null;
  return { primary: full(first), secondary: second?.apiKey ? second : null };
}

/**
 * BUG-030: is this provider's key accepted and are its models listed?
 * One GET /models; no tokens spent. Never throws. The detail is safe to show
 * staff: it never echoes the key or the provider's raw error body.
 * `models` defaults to the model resolveRoute() would use for that provider.
 */
export async function checkProviderHealth(
  name: ProviderName,
  models?: string[],
): Promise<{
  provider: ProviderName;
  ok: boolean;
  status: number | null;
  detail: string;
  listed: Record<string, boolean>;
}> {
  const none = (detail: string, status: number | null = null) => ({
    provider: name,
    ok: false,
    status,
    detail,
    listed: {},
  });
  try {
    const { primary: cfg } = await resolveRoute(undefined, name);
    const want = models?.length ? models : [cfg.model];
    if (!cfg.apiKey) return none(`${name} has no API key configured`);
    const res = await fetch(`${cfg.baseUrl}/models`, {
      headers: { Authorization: `Bearer ${cfg.apiKey}` },
      signal: AbortSignal.timeout(15_000),
    });
    if (res.status === 401 || res.status === 403) return none(`${name} rejected the firm's API key`, res.status);
    if (!res.ok) return none(`${name} answered HTTP ${res.status}`, res.status);
    const j = (await res.json().catch(() => ({}))) as { data?: { id?: string }[] };
    const ids = new Set((j.data ?? []).map((m) => m.id));
    const listed = Object.fromEntries(want.map((m) => [m, ids.has(m)]));
    const missing = want.filter((m) => !listed[m]);
    return missing.length === 0
      ? { provider: name, ok: true, status: res.status, detail: `${name} ok (${want.join(", ")})`, listed }
      : {
          provider: name,
          ok: false,
          status: res.status,
          detail: `${name} key works but model ${missing.join(", ")} is not available`,
          listed,
        };
  } catch {
    return none(`${name} could not be reached`);
  }
}

/**
 * A non-2xx response from the provider. BUG-002: the 429 body used to be read
 * and the response then discarded, so the caller had no way to honor an
 * upstream Retry-After. Message text is unchanged from the plain Error this
 * replaces, so no caller's outward error string shifts.
 */
export class ModelHttpError extends Error {
  constructor(
    public status: number,
    message: string,
    /** Parsed from Retry-After on a 429; undefined when the provider sent none. */
    public retryAfterMs?: number,
  ) {
    super(message);
    this.name = "ModelHttpError";
  }
}

/** A failure before any HTTP status: network error, timeout, or no key configured. */
export class ModelTransportError extends Error {}

/** Worth one try on the backup: the backup has its own key, host and capacity. */
function failsOver(err: unknown): boolean {
  if (err instanceof ModelHttpError) return err.status === 401 || err.status === 403 || err.status >= 500;
  return err instanceof ModelTransportError;
}

/**
 * Retry-After as delta-seconds, per the zoom/client.ts house pattern. Anything
 * else (an RFC 9110 HTTP-date, a negative, a non-number, "0") returns undefined
 * so the caller falls back to its exponential delay, which is exactly what
 * zoomFetch's `Number(header) || 2 ** attempt` does. The caller clamps the
 * value; a provider is not trusted to set an unbounded wait.
 */
function parseRetryAfterMs(header: string | null): number | undefined {
  if (!header) return undefined;
  const seconds = Number(header);
  return Number.isFinite(seconds) && seconds > 0 ? seconds * 1000 : undefined;
}

export interface ModelVisionOptions extends ModelCallOptions {
  /** PNG/JPEG images, sent as data URLs (scanned document pages). */
  images: { data: Buffer; mimeType: "image/png" | "image/jpeg" }[];
}

export async function callModel(options: ModelCallOptions | ModelVisionOptions): Promise<string> {
  const { primary, secondary } = await resolveRoute(options.purpose, options.provider);
  try {
    return await callOnce(primary, options, false);
  } catch (err) {
    if (!secondary || !failsOver(err)) throw err;
    // ponytail: the backup gets the full timeoutMs again, so a timed-out call can
    // take up to 2x timeoutMs end to end. Split the budget if a caller ever minds.
    console.warn(
      `[discovery-ai] purpose=${options.purpose ?? "-"} ${primary.name}:${primary.model} failed ` +
        `(${(err instanceof Error ? err.message : String(err)).slice(0, 120)}); ` +
        `falling back to ${secondary.name}:${secondary.model}`,
    );
    return callOnce(secondary, options, true);
  }
}

async function callOnce(
  cfg: ProviderConfig,
  options: ModelCallOptions | ModelVisionOptions,
  fallback: boolean,
): Promise<string> {
  if (!cfg.apiKey) {
    const env = cfg.name === "openai" ? "OPENAI_API_KEY" : "XAI_API_KEY";
    throw new ModelTransportError(`${cfg.name} has no API key (Settings → Inference or ${env})`);
  }
  const timeoutMs = options.timeoutMs ?? 300_000;

  let userText = options.userPrompt;
  if (options.jsonSchema) {
    userText +=
      "\n\nIMPORTANT: Respond with ONLY valid JSON (no markdown code fences, no explanatory text before or after). " +
      "The JSON must conform to this schema:\n" +
      options.jsonSchema;
  }

  // Vision: scanned pages ride along as image_url data-URL parts (used by the
  // parse/normalize step for image-based PDFs; approved for doc images only).
  const images = "images" in options ? options.images : [];
  const userContent =
    images.length === 0
      ? userText
      : [
          { type: "text", text: userText },
          ...images.map((img) => ({
            type: "image_url",
            image_url: { url: `data:${img.mimeType};base64,${img.data.toString("base64")}` },
          })),
        ];

  const body: Record<string, unknown> = {
    model: cfg.model,
    messages: [
      ...(options.systemPrompt ? [{ role: "system", content: options.systemPrompt }] : []),
      { role: "user", content: userContent },
    ],
  };
  if (options.jsonSchema || options.jsonMode) {
    body.response_format = { type: "json_object" };
  }

  const controller = new AbortController();
  const timer = setTimeout(() => controller.abort(), timeoutMs);
  const startedAt = Date.now();
  let res: Response;
  try {
    res = await fetch(`${cfg.baseUrl}/chat/completions`, {
      method: "POST",
      headers: {
        "Content-Type": "application/json",
        Authorization: `Bearer ${cfg.apiKey}`,
      },
      body: JSON.stringify(body),
      signal: controller.signal,
      // Node's global fetch forwards an undici dispatcher; RequestInit does not
      // type the option, hence the cast.
      dispatcher: aiDispatcher,
    } as RequestInit & { dispatcher: Agent });
  } catch (err) {
    // BUG-003: keep the underlying error. An undici fetch failure stringifies to
    // the useless "fetch failed"; the real code (UND_ERR_HEADERS_TIMEOUT,
    // ECONNRESET, ...) only lives on `cause`. Messages are unchanged on purpose
    // so no caller's outward error text shifts.
    if (controller.signal.aborted) {
      throw new ModelTransportError(`${cfg.name} call timed out after ${timeoutMs}ms`, { cause: err });
    }
    throw new ModelTransportError(
      `${cfg.name} request failed: ${err instanceof Error ? err.message : String(err)}`,
      { cause: err },
    );
  } finally {
    clearTimeout(timer);
  }

  if (!res.ok) {
    const errBody = await res.text().catch(() => "");
    throw new ModelHttpError(
      res.status,
      `${cfg.name} HTTP ${res.status}: ${errBody.slice(0, 500)}`,
      res.status === 429 ? parseRetryAfterMs(res.headers.get("retry-after")) : undefined,
    );
  }

  const data = (await res.json()) as {
    choices?: { message?: { content?: string }; finish_reason?: string }[];
    usage?: { prompt_tokens?: number; completion_tokens?: number };
  };

  // Provider telemetry (PRD P1-2): who answered, for what, tokens, latency, fallback.
  console.log(
    `[discovery-ai] provider=${cfg.name} model=${cfg.model} purpose=${options.purpose ?? "-"} fallback=${fallback} prompt_tokens=${data.usage?.prompt_tokens ?? "?"} completion_tokens=${data.usage?.completion_tokens ?? "?"} ms=${Date.now() - startedAt}`
  );

  const content = data.choices?.[0]?.message?.content;
  if (typeof content !== "string" || content.length === 0) {
    throw new Error(`${cfg.name} returned no content (finish_reason=${data.choices?.[0]?.finish_reason ?? "unknown"})`);
  }
  return content;
}

/**
 * JSON-mode call. Same extraction behavior as the legacy callModelJson:
 * strips markdown fences and leading prose before parsing, then runs the
 * caller's parser/validator over the parsed value.
 */
export async function callModelJson<T>(
  options: ModelCallOptions,
  parser: (data: unknown) => T
): Promise<T> {
  const raw = await callModel(options);
  let jsonStr = raw.trim();

  const jsonMatch = jsonStr.match(/```(?:json)?\s*\n?([\s\S]*?)\n?```/);
  if (jsonMatch) {
    jsonStr = jsonMatch[1].trim();
  }

  if (!jsonStr.startsWith("{") && !jsonStr.startsWith("[")) {
    const objStart = jsonStr.indexOf("{");
    const arrStart = jsonStr.indexOf("[");
    const start = objStart === -1 ? arrStart : arrStart === -1 ? objStart : Math.min(objStart, arrStart);
    if (start !== -1) {
      jsonStr = jsonStr.slice(start);
    }
  }

  const parsed = JSON.parse(jsonStr);
  return parser(parsed);
}
