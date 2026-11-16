/**
 * Settings → Inference resolution and the secondary fallback (BUG-033,
 * PRD-rogs-rfp-discovery stage 0 item 2). firm-settings is mocked; fetch is
 * stubbed and records which provider/model/key each call went to.
 */
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { InferenceConfig } from "../inference-purposes";

const state: { inference: InferenceConfig; secrets: { openai: string | null; xai: string | null } } = {
  inference: { primary: null, secondary: null, overrides: {} },
  secrets: { openai: null, xai: null },
};

vi.mock("@/lib/firm-settings", () => ({
  getFirmSettings: async () => ({ inference: state.inference }),
  getFirmSecrets: async () => state.secrets,
  // "sealed:<key>" stands in for real ciphertext.
  openSecret: (v: string | null) => (v?.startsWith("sealed:") ? v.slice(7) : null),
}));

import { ModelHttpError, callModel, resolveRoute } from "../model-provider";

type Sent = { url: string; model: string; auth: string };
let sent: Sent[];

/** Each entry answers one fetch in order: a status number, or "net" to throw. */
function stubFetch(...answers: Array<number | "net">) {
  sent = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string, init: RequestInit) => {
      sent.push({
        url,
        model: JSON.parse(String(init.body)).model,
        auth: String((init.headers as Record<string, string>).Authorization),
      });
      const a = answers[sent.length - 1] ?? 200;
      if (a === "net") throw new Error("fetch failed");
      if (a !== 200) return new Response("nope", { status: a });
      return new Response(JSON.stringify({ choices: [{ message: { content: "ok" } }] }), { status: 200 });
    }),
  );
}

const OPTS = { systemPrompt: "s", userPrompt: "u" };
const SEEDED: InferenceConfig = {
  primary: { provider: "openai", model: "gpt-6.1-sol" },
  secondary: { provider: "xai", model: "grok-4.6" },
  overrides: { "discovery.questions": "openai:gpt-6.1-terra" },
};

beforeEach(() => {
  state.inference = structuredClone(SEEDED);
  state.secrets = { openai: null, xai: null };
  process.env.OPENAI_API_KEY = "env-openai";
  process.env.XAI_API_KEY = "env-xai";
  process.env.DISCOVERY_AI_PROVIDER = "xai";
  process.env.XAI_DISCOVERY_MODEL = "grok-env";
  delete process.env.EMAIL_MATCH_MODEL;
  vi.spyOn(console, "log").mockImplementation(() => {});
  vi.spyOn(console, "warn").mockImplementation(() => {});
});

afterEach(() => {
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

describe("resolution", () => {
  it("a purpose override wins over the primary", async () => {
    stubFetch(200);
    await callModel({ ...OPTS, purpose: "discovery.questions" });
    expect(sent[0]).toMatchObject({ model: "gpt-6.1-terra", url: "https://api.openai.com/v1/chat/completions" });
  });

  it("a blank or missing override uses the primary", async () => {
    state.inference.overrides = { "discovery.validate": "" } as InferenceConfig["overrides"];
    stubFetch(200, 200);
    await callModel({ ...OPTS, purpose: "discovery.validate" });
    await callModel({ ...OPTS, purpose: "meeting_prep" });
    expect(sent.map((s) => s.model)).toEqual(["gpt-6.1-sol", "gpt-6.1-sol"]);
  });

  it("empty settings fall back to the env provider and model", async () => {
    state.inference = { primary: null, secondary: null, overrides: {} };
    stubFetch(200);
    await callModel({ ...OPTS, purpose: "discovery.questions" });
    expect(sent[0]).toMatchObject({ model: "grok-env", auth: "Bearer env-xai", url: "https://api.x.ai/v1/chat/completions" });
  });

  it("a key saved in Settings beats the env key", async () => {
    state.secrets.openai = "sealed:settings-openai";
    stubFetch(200);
    await callModel(OPTS);
    expect(sent[0].auth).toBe("Bearer settings-openai");
  });

  it("EMAIL_MATCH_MODEL applies only when there is no override for the sol matcher", async () => {
    process.env.EMAIL_MATCH_MODEL = "gpt-env-match";
    expect((await resolveRoute("email.sol_matcher")).primary.model).toBe("gpt-env-match");
    state.inference.overrides["email.sol_matcher"] = "openai:gpt-6.1-terra";
    expect((await resolveRoute("email.sol_matcher")).primary.model).toBe("gpt-6.1-terra");
  });

  it("an explicit provider forces that provider with no backup", async () => {
    const r = await resolveRoute("discovery.questions", "xai");
    expect(r.primary).toMatchObject({ name: "xai", model: "grok-4.6" });
    expect(r.secondary).toBeNull();
  });
});

describe("secondary fallback", () => {
  it("retries once on the secondary after a 401", async () => {
    stubFetch(401, 200);
    await expect(callModel(OPTS)).resolves.toBe("ok");
    expect(sent.map((s) => s.model)).toEqual(["gpt-6.1-sol", "grok-4.6"]);
    expect(sent[1].auth).toBe("Bearer env-xai");
  });

  it("retries once on the secondary after a 5xx and after a network error", async () => {
    stubFetch(503, 200);
    await expect(callModel(OPTS)).resolves.toBe("ok");
    stubFetch("net", 200);
    await expect(callModel(OPTS)).resolves.toBe("ok");
    expect(sent).toHaveLength(2);
  });

  it("does not fall back on a 429; the caller's retry owns rate limits", async () => {
    stubFetch(429, 200);
    await expect(callModel(OPTS)).rejects.toBeInstanceOf(ModelHttpError);
    expect(sent).toHaveLength(1);
  });

  it("does not fall back when the secondary has no key", async () => {
    delete process.env.XAI_API_KEY;
    stubFetch(401, 200);
    const err = (await callModel(OPTS).catch((e: unknown) => e)) as ModelHttpError;
    expect(err.status).toBe(401);
    expect(sent).toHaveLength(1);
  });

  it("surfaces the secondary's error when both fail, after exactly two calls", async () => {
    stubFetch(401, 403);
    const err = (await callModel(OPTS).catch((e: unknown) => e)) as ModelHttpError;
    expect(err.status).toBe(403);
    expect(err.message).toMatch(/^xai HTTP 403/);
    expect(sent).toHaveLength(2);
  });

  it("uses the secondary when the primary has no key at all", async () => {
    delete process.env.OPENAI_API_KEY;
    stubFetch(200);
    await expect(callModel(OPTS)).resolves.toBe("ok");
    expect(sent.map((s) => s.model)).toEqual(["grok-4.6"]);
  });

  it("logs purpose and the fallback flag", async () => {
    const log = vi.spyOn(console, "log").mockImplementation(() => {});
    stubFetch(500, 200);
    await callModel({ ...OPTS, purpose: "meeting_prep" });
    expect(String(log.mock.calls.at(-1)?.[0])).toMatch(
      /provider=xai model=grok-4\.6 purpose=meeting_prep fallback=true prompt_tokens=.* ms=\d+/,
    );
  });
});
