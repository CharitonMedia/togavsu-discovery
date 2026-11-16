import { describe, it, expect, vi } from "vitest";
import { classifyFile, type ClassifyAiCaller } from "../classifier";

const baseArgs = {
  filename: "chase_checking_march_2026.pdf",
  fileType: "application/pdf",
  firstWords:
    "JPMorgan Chase Bank Statement. Account ending 1234. Statement period 03/01/2026 through 03/31/2026. Opening balance $4,200.17.",
};

describe("classifyFile", () => {
  it("returns a single-tag classification verbatim from model output", async () => {
    const caller: ClassifyAiCaller = vi.fn().mockResolvedValue({
      doc_types: ["bank_statement"],
      confidence: "high",
      notes: "Statement from JPMorgan Chase for account ending 1234.",
    });

    const result = await classifyFile(baseArgs, caller);

    expect(result).toEqual({
      docTypes: ["bank_statement"],
      confidence: "high",
      notes: "Statement from JPMorgan Chase for account ending 1234.",
    });
    expect(caller).toHaveBeenCalledOnce();
  });

  it("preserves multi-tag classifications (e.g. packet containing both tax_return and paystub)", async () => {
    const caller: ClassifyAiCaller = vi.fn().mockResolvedValue({
      doc_types: ["tax_return", "paystub"],
      confidence: "medium",
      notes: null,
    });

    const result = await classifyFile(
      { ...baseArgs, filename: "2025_tax_packet.pdf" },
      caller,
    );

    expect(result.docTypes).toEqual(["tax_return", "paystub"]);
    expect(result.confidence).toBe("medium");
    expect(result.notes).toBeNull();
  });

  it("falls back to [unknown] on unparseable model response (non-object)", async () => {
    const caller: ClassifyAiCaller = vi
      .fn()
      .mockResolvedValue("I think it's probably a bank statement but not sure");

    const result = await classifyFile(baseArgs, caller);

    expect(result.docTypes).toEqual(["unknown"]);
    expect(result.confidence).toBe("low");
    expect(result.notes).toMatch(/not a JSON object/);
  });

  it("filters out-of-taxonomy tags and keeps only valid ones", async () => {
    const caller: ClassifyAiCaller = vi.fn().mockResolvedValue({
      doc_types: ["bank_statement", "not_a_real_tag", "foo_bar"],
      confidence: "high",
    });

    const result = await classifyFile(baseArgs, caller);

    expect(result.docTypes).toEqual(["bank_statement"]);
    expect(result.confidence).toBe("high");
  });

  it("falls back when no returned tags are in the taxonomy", async () => {
    const caller: ClassifyAiCaller = vi.fn().mockResolvedValue({
      doc_types: ["foo", "bar"],
      confidence: "high",
    });

    const result = await classifyFile(baseArgs, caller);

    expect(result.docTypes).toEqual(["unknown"]);
    expect(result.notes).toMatch(/no valid taxonomy tags/);
  });

  it("falls back when doc_types is missing entirely", async () => {
    const caller: ClassifyAiCaller = vi.fn().mockResolvedValue({
      confidence: "high",
      notes: "ok",
    });

    const result = await classifyFile(baseArgs, caller);

    expect(result.docTypes).toEqual(["unknown"]);
    expect(result.notes).toMatch(/missing doc_types/);
  });

  it("does not throw on API failure; returns unknown fallback with error notes", async () => {
    const caller: ClassifyAiCaller = vi
      .fn()
      .mockRejectedValue(new Error("claude CLI exit 1: stream closed"));

    const result = await classifyFile(baseArgs, caller);

    expect(result.docTypes).toEqual(["unknown"]);
    expect(result.confidence).toBe("low");
    expect(result.notes).toMatch(/classifier call failed/);
    expect(result.notes).toMatch(/stream closed/);
  });

  it("normalizes unexpected confidence values to low", async () => {
    const caller: ClassifyAiCaller = vi.fn().mockResolvedValue({
      doc_types: ["receipt"],
      confidence: "absolutely-sure",
    });

    const result = await classifyFile(baseArgs, caller);

    expect(result.confidence).toBe("low");
    expect(result.docTypes).toEqual(["receipt"]);
  });
});
