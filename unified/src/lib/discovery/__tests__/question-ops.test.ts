import { describe, expect, it } from "vitest";
import { isAdjacentRun, mergeFields, renumber, splitNumbers, unionGrounds, type OpQuestion } from "../question-ops";

const q = (over: Partial<OpQuestion>): OpQuestion => ({
  id: "x",
  questionNumber: "1",
  originalText: "text",
  simplifiedText: null,
  questionType: "interrogatory",
  isObjectionable: false,
  objectionGrounds: null,
  objectionText: null,
  objectionNote: null,
  subParts: null,
  answerType: "text",
  validationHint: null,
  attorneyNotes: null,
  sortOrder: 1,
  ...over,
});

describe("splitNumbers", () => {
  it("suffixes a/b/c", () => {
    expect(splitNumbers("5", 3)).toEqual(["5a", "5b", "5c"]);
  });
  it("rolls past z", () => {
    const n = splitNumbers("1", 28);
    expect(n[25]).toBe("1z");
    expect(n[26]).toBe("1aa");
    expect(n[27]).toBe("1ab");
  });
});

describe("renumber", () => {
  it("assigns 1..n in order", () => {
    expect(renumber(["c", "a", "b"])).toEqual([
      { id: "c", sortOrder: 1 },
      { id: "a", sortOrder: 2 },
      { id: "b", sortOrder: 3 },
    ]);
  });
});

describe("isAdjacentRun", () => {
  const order = ["a", "b", "c", "d"];
  it("accepts contiguous ids in any input order", () => {
    expect(isAdjacentRun(order, ["b", "c"])).toBe(true);
    expect(isAdjacentRun(order, ["d", "b", "c"])).toBe(true);
  });
  it("rejects gaps, unknown ids, duplicates, and fewer than two", () => {
    expect(isAdjacentRun(order, ["a", "c"])).toBe(false);
    expect(isAdjacentRun(order, ["a", "z"])).toBe(false);
    expect(isAdjacentRun(order, ["a", "a"])).toBe(false);
    expect(isAdjacentRun(order, ["a"])).toBe(false);
  });
});

describe("unionGrounds", () => {
  it("dedupes case-insensitively and keeps first-seen order", () => {
    expect(unionGrounds(["Overbroad, Vague", null, "vague; Privilege"])).toBe("Overbroad, Vague, Privilege");
    expect(unionGrounds([null, ""])).toBeNull();
  });
  it("caps at the column length", () => {
    expect(unionGrounds(["x".repeat(150)])!.length).toBe(100);
  });
});

describe("mergeFields", () => {
  it("joins text, ORs objections, unions grounds, labels first–last", () => {
    const m = mergeFields([
      q({ id: "a", questionNumber: "3", originalText: "State your name.", simplifiedText: "Your name?", validationHint: "Full legal name", subParts: [{ part_label: "a", text: "x" }] }),
      q({ id: "b", questionNumber: "4", originalText: "State your address.", isObjectionable: true, objectionGrounds: "Privacy", objectionText: "Calls for private info" }),
      q({ id: "c", questionNumber: "5", originalText: "State your age.", simplifiedText: "How old?", objectionGrounds: "privacy, Relevance", validationHint: "Years" }),
    ]);
    expect(m.questionNumber).toBe("3–5");
    expect(m.originalText).toBe("State your name.\n\nState your address.\n\nState your age.");
    expect(m.simplifiedText).toBe("Your name?\n\nHow old?");
    expect(m.isObjectionable).toBe(true);
    expect(m.objectionGrounds).toBe("Privacy, Relevance");
    expect(m.objectionText).toBe("Calls for private info");
    expect(m.validationHint).toBe("Full legal name Years");
    expect(m.subParts).toEqual([{ part_label: "a", text: "x" }]);
  });
  it("leaves empty fields null", () => {
    const m = mergeFields([q({ id: "a" }), q({ id: "b", questionNumber: "2" })]);
    expect(m.simplifiedText).toBeNull();
    expect(m.isObjectionable).toBe(false);
    expect(m.validationHint).toBeNull();
    expect(m.subParts).toBeNull();
  });
});
