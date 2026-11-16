import { describe, it, expect, vi } from "vitest";
import {
  checkResponsiveness,
  type ResponsivenessAiCaller,
} from "../rfp-ai-responsiveness";

const base = {
  filename: "chase_march_2026.pdf",
  mimeType: "application/pdf",
  firstWords:
    "JPMorgan Chase Bank Statement for account ending 1234. Statement period 03/01/2026 through 03/31/2026. Opening balance $4,200.17.",
  requestText:
    "Produce all bank statements and financial records for the period 2026-01-01 through 2026-03-31.",
  docTypes: ["bank_statement" as const],
};

describe("checkResponsiveness (C5 real AI call)", () => {
  it("returns the model's assessment verbatim when valid", async () => {
    const caller: ResponsivenessAiCaller = vi.fn().mockResolvedValue({
      assessment: "responsive",
      notes: "Statement matches the requested Q1 2026 window.",
    });

    const r = await checkResponsiveness(base, caller);

    expect(r.assessment).toBe("responsive");
    expect(r.notes).toBe("Statement matches the requested Q1 2026 window.");
    expect(r.checkedAt).toMatch(/^\d{4}-\d{2}-\d{2}T/);
    expect(caller).toHaveBeenCalledOnce();
  });

  it("passes scope_flag through", async () => {
    const caller: ResponsivenessAiCaller = vi.fn().mockResolvedValue({
      assessment: "scope_flag",
      notes: "Document is from 2025 — outside requested window.",
    });
    const r = await checkResponsiveness(base, caller);
    expect(r.assessment).toBe("scope_flag");
  });

  it("passes partially_responsive and non_responsive through", async () => {
    const a: ResponsivenessAiCaller = vi
      .fn()
      .mockResolvedValue({ assessment: "partially_responsive", notes: "partial" });
    expect((await checkResponsiveness(base, a)).assessment).toBe("partially_responsive");

    const b: ResponsivenessAiCaller = vi
      .fn()
      .mockResolvedValue({ assessment: "non_responsive", notes: "off-topic" });
    expect((await checkResponsiveness(base, b)).assessment).toBe("non_responsive");
  });

  it("returns unknown without calling AI when requestText is empty", async () => {
    const caller: ResponsivenessAiCaller = vi.fn();
    const r = await checkResponsiveness({ ...base, requestText: "" }, caller);
    expect(r.assessment).toBe("unknown");
    expect(caller).not.toHaveBeenCalled();
  });

  it("returns unknown on AI call failure (never throws)", async () => {
    const caller: ResponsivenessAiCaller = vi
      .fn()
      .mockRejectedValue(new Error("claude CLI unavailable"));
    const r = await checkResponsiveness(base, caller);
    expect(r.assessment).toBe("unknown");
    expect(r.notes).toMatch(/claude CLI unavailable/);
  });

  it("returns unknown for invalid assessment values", async () => {
    const caller: ResponsivenessAiCaller = vi.fn().mockResolvedValue({
      assessment: "totally-made-up",
      notes: "ignore me",
    });
    const r = await checkResponsiveness(base, caller);
    expect(r.assessment).toBe("unknown");
    expect(r.notes).toMatch(/unrecognized assessment/);
  });

  it("returns unknown when response is not an object", async () => {
    const caller: ResponsivenessAiCaller = vi
      .fn()
      .mockResolvedValue("I think it's probably responsive");
    const r = await checkResponsiveness(base, caller);
    expect(r.assessment).toBe("unknown");
    expect(r.notes).toMatch(/not a JSON object/);
  });

  it("accepts a file buffer path when firstWords is not provided (text/plain)", async () => {
    const caller: ResponsivenessAiCaller = vi.fn(async ({ userPrompt }) => {
      expect(userPrompt).toContain("Hello from the buffer");
      return { assessment: "responsive", notes: "ok" };
    });
    const r = await checkResponsiveness(
      {
        ...base,
        firstWords: undefined,
        fileBuffer: Buffer.from("Hello from the buffer. This is plain text."),
        mimeType: "text/plain",
      },
      caller,
    );
    expect(r.assessment).toBe("responsive");
  });

  it("does NOT include any privilege field in the result (privilege is agents-only)", async () => {
    const caller: ResponsivenessAiCaller = vi.fn().mockResolvedValue({
      assessment: "responsive",
      notes: "ok",
      privilege: { flagged: true, basis: "Attorney Work Product" },
    });
    const r = (await checkResponsiveness(base, caller)) as unknown as Record<string, unknown>;
    expect(r.privilege).toBeUndefined();
    expect(Object.keys(r).sort()).toEqual(["assessment", "checkedAt", "notes"]);
  });

  it("calls the AI with a prompt that names the doc_types and the request verbatim", async () => {
    let capturedUser = "";
    let capturedSystem = "";
    const caller: ResponsivenessAiCaller = vi.fn(async (args) => {
      capturedUser = args.userPrompt;
      capturedSystem = args.systemPrompt;
      return { assessment: "responsive", notes: "ok" };
    });
    await checkResponsiveness(base, caller);
    expect(capturedSystem).toContain("Missouri family law firm");
    expect(capturedSystem).toContain("responsive|partially_responsive|non_responsive|scope_flag");
    expect(capturedUser).toContain("bank_statement");
    expect(capturedUser).toContain(base.requestText);
    expect(capturedUser).toContain(base.filename);
  });
});
