/**
 * model-provider reliability tests (PRD-meeting-prep-ai-reliability).
 *
 * Stage 1 (BUG-003): every throw out of callModel's fetch try/catch carries the
 * underlying error on `.cause`, and the outward `message` is unchanged.
 * Stage 2 (BUG-004): the fetch is dispatched through an Agent whose header/body
 * timeouts sit above every timeoutMs this codebase uses, so undici's 300s
 * default can no longer cut in under the app's own AbortController.
 * Stage 3 (BUG-002): a 429 surfaces its Retry-After to the caller.
 */
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

// Empty Settings → Inference: these tests exercise the env fallback path and
// must never reach a real database. Resolution itself: model-provider-settings.test.ts.
vi.mock("@/lib/firm-settings", () => ({
  getFirmSettings: async () => ({ inference: { primary: null, secondary: null, overrides: {} } }),
  getFirmSecrets: async () => ({ openai: null, xai: null }),
  openSecret: () => null,
}));

import { AI_DISPATCHER_TIMEOUT_MS, ModelHttpError, callModel } from "../model-provider";

const OPTS = { systemPrompt: "sys", userPrompt: "user" };

beforeEach(() => {
  process.env.DISCOVERY_AI_PROVIDER = "xai";
  process.env.XAI_API_KEY = "test-key";
  // No backup provider: these tests pin single-call behaviour.
  delete process.env.OPENAI_API_KEY;
});

afterEach(() => {
  vi.unstubAllGlobals();
  vi.useRealTimers();
  vi.restoreAllMocks();
});

function okResponse(content: string): Response {
  return new Response(JSON.stringify({ choices: [{ message: { content } }] }), {
    status: 200,
    headers: { "content-type": "application/json" },
  });
}

describe("Stage 1 (BUG-003) — cause preservation", () => {
  it("attaches the original error as `cause` on a request failure", async () => {
    // The real shape: undici stringifies to "fetch failed" and hides the code on cause.
    const underlying = Object.assign(new Error("fetch failed"), {
      cause: Object.assign(new Error("Headers Timeout Error"), { code: "UND_ERR_HEADERS_TIMEOUT" }),
    });
    vi.stubGlobal("fetch", vi.fn().mockRejectedValue(underlying));

    const err = await callModel(OPTS).then(
      () => null,
      (e: unknown) => e as Error,
    );

    expect(err).toBeInstanceOf(Error);
    // Message unchanged from today: no new text, only a new `cause`.
    expect(err!.message).toBe("xai request failed: fetch failed");
    // The original error OBJECT, not a re-stringified message.
    expect(err!.cause).toBe(underlying);
    expect((err!.cause as Error).cause).toMatchObject({ code: "UND_ERR_HEADERS_TIMEOUT" });
  });

  it("attaches the original error as `cause` on the abort/timeout branch", async () => {
    vi.useFakeTimers();
    const abortErr = Object.assign(new Error("This operation was aborted"), { name: "AbortError" });
    vi.stubGlobal(
      "fetch",
      vi.fn(
        (_url: string, init: RequestInit) =>
          new Promise((_resolve, reject) => {
            init.signal!.addEventListener("abort", () => reject(abortErr));
          }),
      ),
    );

    const promise = callModel({ ...OPTS, timeoutMs: 1_000 });
    const settled = promise.then(
      () => null,
      (e: unknown) => e as Error,
    );
    await vi.advanceTimersByTimeAsync(1_000);
    const err = await settled;

    expect(err!.message).toBe("xai call timed out after 1000ms");
    expect(err!.cause).toBe(abortErr);
  });

  it("leaves the happy path untouched", async () => {
    vi.stubGlobal("fetch", vi.fn().mockResolvedValue(okResponse("hello")));
    await expect(callModel(OPTS)).resolves.toBe("hello");
  });
});

describe("Stage 2 (BUG-004) — dispatcher ceiling", () => {
  // QC finding: at test-scale timings, Node's DEFAULT agent already carries a
  // 300s ceiling, so a "slow response completes" assertion passes with or
  // without our dispatcher and proves nothing about it. AC1 is therefore
  // established by two things that ARE load-bearing: the wiring test below
  // (which goes red the moment the dispatcher option is removed) and the
  // control test (which proves headersTimeout is what actually kills a call).
  // The remaining tests are regression guards and are labeled as such.

  it("wires a dispatcher onto the fetch, with a ceiling clear of every timeoutMs in the repo", async () => {
    const spy = vi.fn().mockResolvedValue(okResponse("x"));
    vi.stubGlobal("fetch", spy);

    await callModel({ ...OPTS, timeoutMs: 330_000 });

    const init = spy.mock.calls[0][1] as { dispatcher?: unknown };
    expect(init.dispatcher).toBeDefined();
    // The largest timeoutMs any call site passes today is process-questions.ts's
    // 600_000. Equal is not enough: it would race the AbortController at the
    // same instant. If a call site ever raises its timeout past this, fix the
    // ceiling rather than this assertion.
    expect(AI_DISPATCHER_TIMEOUT_MS).toBeGreaterThan(600_000);
  });

  it("proves a headers timeout below the first byte is what kills a call", async () => {
    // The mechanism BUG-004 describes, reproduced small. undici's timeout wheel
    // has ~1s granularity, so every value here has to clear that floor.
    const { createServer } = await import("node:http");
    const server = createServer((_req, res) => {
      setTimeout(() => {
        res.writeHead(200, { "content-type": "application/json" });
        res.end(JSON.stringify({ choices: [{ message: { content: "slow but fine" } }] }));
      }, 2_500);
    });
    await new Promise<void>((r) => server.listen(0, "127.0.0.1", r));
    const port = (server.address() as { port: number }).port;

    try {
      const { Agent } = await import("undici");
      const tight = new Agent({ headersTimeout: 1_000, bodyTimeout: 1_000 });
      const err = await fetch(`http://127.0.0.1:${port}/`, {
        dispatcher: tight,
      } as RequestInit & { dispatcher: InstanceType<typeof Agent> }).then(
        () => null,
        (e: unknown) => e as Error,
      );

      // This is precisely how a 330s meeting-prep call died under an
      // unconfigured 300s default: a transport error, no app-level abort.
      expect(err).not.toBeNull();
      expect(err!.message).toBe("fetch failed");
      expect((err!.cause as { code?: string })?.code).toBe("UND_ERR_HEADERS_TIMEOUT");
    } finally {
      server.close();
    }
  }, 20_000);

  it("regression guard: a slow first byte still completes normally", async () => {
    const { createServer } = await import("node:http");
    const server = createServer((_req, res) => {
      setTimeout(() => {
        res.writeHead(200, { "content-type": "application/json" });
        res.end(JSON.stringify({ choices: [{ message: { content: "slow but fine" } }] }));
      }, 2_500);
    });
    await new Promise<void>((r) => server.listen(0, "127.0.0.1", r));
    const port = (server.address() as { port: number }).port;
    process.env.XAI_BASE_URL = `http://127.0.0.1:${port}/v1`;

    try {
      await expect(callModel({ ...OPTS, timeoutMs: 8_000 })).resolves.toBe("slow but fine");
    } finally {
      delete process.env.XAI_BASE_URL;
      server.close();
    }
  }, 20_000);

  it("regression guard: the app's AbortController, not the transport, cuts off a hung call", async () => {
    const { createServer } = await import("node:http");
    const server = createServer(() => {
      /* stall: never respond */
    });
    await new Promise<void>((r) => server.listen(0, "127.0.0.1", r));
    const port = (server.address() as { port: number }).port;
    process.env.XAI_BASE_URL = `http://127.0.0.1:${port}/v1`;

    try {
      const err = await callModel({ ...OPTS, timeoutMs: 700 }).then(
        () => null,
        (e: unknown) => e as Error,
      );
      expect(err!.message).toBe("xai call timed out after 700ms");
      expect(String((err!.cause as Error)?.message)).not.toMatch(/Headers Timeout/i);
    } finally {
      delete process.env.XAI_BASE_URL;
      server.close();
    }
  }, 15_000);
});

describe("Stage 3 (BUG-002) — Retry-After surfacing", () => {
  it("throws ModelHttpError carrying status and Retry-After on a 429", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn().mockResolvedValue(
        new Response("rate limited", { status: 429, headers: { "retry-after": "3" } }),
      ),
    );

    const err = (await callModel(OPTS).catch((e: unknown) => e)) as ModelHttpError;

    expect(err).toBeInstanceOf(ModelHttpError);
    expect(err.status).toBe(429);
    expect(err.retryAfterMs).toBe(3_000);
    // Message byte-identical to today's so no caller's outward text shifts.
    expect(err.message).toBe("xai HTTP 429: rate limited");
  });

  it("leaves retryAfterMs undefined for a non-429 error and for a 429 with no header", async () => {
    vi.stubGlobal("fetch", vi.fn().mockResolvedValue(new Response("boom", { status: 500 })));
    const e500 = (await callModel(OPTS).catch((e: unknown) => e)) as ModelHttpError;
    expect(e500.status).toBe(500);
    expect(e500.retryAfterMs).toBeUndefined();

    vi.stubGlobal("fetch", vi.fn().mockResolvedValue(new Response("slow down", { status: 429 })));
    const e429 = (await callModel(OPTS).catch((e: unknown) => e)) as ModelHttpError;
    expect(e429.status).toBe(429);
    expect(e429.retryAfterMs).toBeUndefined();
  });

  it("degrades to undefined for every Retry-After form it does not parse", async () => {
    // zoomFetch's `Number(header) || 2 ** attempt` treats all of these as a
    // fallback; an HTTP-date (RFC 9110's other legal form) is deliberately
    // among them rather than being half-parsed.
    for (const header of ["0", "-5", "abc", "", "Wed, 21 Oct 2026 07:28:00 GMT"]) {
      vi.stubGlobal(
        "fetch",
        vi.fn().mockResolvedValue(new Response("x", { status: 429, headers: { "retry-after": header } })),
      );
      const err = (await callModel(OPTS).catch((e: unknown) => e)) as ModelHttpError;
      expect(err.retryAfterMs, `header ${JSON.stringify(header)}`).toBeUndefined();
    }
  });
});
