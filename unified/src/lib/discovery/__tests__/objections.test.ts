import { describe, it, expect, vi } from "vitest";
vi.mock("@/lib/db", () => ({ db: {} }));
import { normalizeGrounds, renderObjectionText } from "../objections";

describe("normalizeGrounds", () => {
  it("maps prompt phrases and keys, dedupes, drops unknowns", () => {
    expect(normalizeGrounds("Overbroad time range, vague or ambiguous, compound, privilege, irrelevant, unduly burdensome")).toEqual(
      ["overbroad", "vague", "compound", "privileged", "relevance", "burdensome"],
    );
    expect(normalizeGrounds("assumes facts, legal conclusion, assumes_facts, bogus")).toEqual(["assumes_facts", "legal_conclusion"]);
    expect(normalizeGrounds("overbroad,burdensome")).toEqual(["overbroad", "burdensome"]);
  });
  it("handles null/empty", () => {
    expect(normalizeGrounds(null)).toEqual([]);
    expect(normalizeGrounds("")).toEqual([]);
  });
});

describe("renderObjectionText", () => {
  it("fills placeholders", () => {
    expect(renderObjectionText("{{party}} objects to this {{request_noun}}.", { party: "Plaintiff", requestNoun: "request" }))
      .toBe("Plaintiff objects to this request.");
  });
});
