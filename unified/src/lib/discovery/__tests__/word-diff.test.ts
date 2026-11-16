import { describe, expect, it } from "vitest";
import { wordDiff } from "../word-diff";

describe("wordDiff", () => {
  it("identical text is one same span", () => {
    expect(wordDiff("12 Elm St", "12  Elm\nSt")).toEqual([{ op: "same", text: "12 Elm St" }]);
  });

  it("marks insertions and deletions in place", () => {
    expect(wordDiff("I lived at 12 Elm St", "I lived at 14 Elm St from 2021")).toEqual([
      { op: "same", text: "I lived at" },
      { op: "del", text: "12" },
      { op: "ins", text: "14" },
      { op: "same", text: "Elm St" },
      { op: "ins", text: "from 2021" },
    ]);
  });

  it("empty sides", () => {
    expect(wordDiff("", "new answer")).toEqual([{ op: "ins", text: "new answer" }]);
    expect(wordDiff("old answer", "")).toEqual([{ op: "del", text: "old answer" }]);
    expect(wordDiff("", "")).toEqual([]);
  });

  it("rebuilds both sides from the spans", () => {
    const a = "the quick brown fox jumps over the lazy dog";
    const b = "a quick red fox jumped over the dog today";
    const spans = wordDiff(a, b);
    const side = (skip: string) => spans.filter((s) => s.op !== skip).map((s) => s.text).join(" ");
    expect(side("ins")).toBe(a);
    expect(side("del")).toBe(b);
  });
});
