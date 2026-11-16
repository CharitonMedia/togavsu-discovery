import { describe, it, expect, vi } from "vitest";
import { readFileSync } from "node:fs";
import { join } from "node:path";
import { parseDocument, extractDefinitionsAndInstructions } from "../parse-document";

vi.mock("../model-provider", () => ({ callModel: vi.fn() }));
const fx = (n: string) => readFileSync(join(__dirname, "fixtures", n));

describe("parseDocument Word handling", () => {
  it("parses a legacy .doc (OLE) via conversion", async () => {
    const t = await parseDocument(fx("fictitious-word97.doc"), "x.doc");
    expect(t).toContain("Zanzibar Widgets LLC");
    expect(t).toContain("forty gizmos");
  }, 150_000);

  it("parses a Strict OOXML .docx", async () => {
    const t = await parseDocument(fx("strict-ooxml.docx"), "x.docx");
    expect(t).toContain("Strict Quillfeather Agreement");
    expect(t).toContain("forty gizmos");
  }, 150_000);
});

describe("extractDefinitionsAndInstructions", () => {
  // Fixture text: docs/model-comparison/fixtures (fictitious, Stage 7).
  const served = (n: string) =>
    parseDocument(readFileSync(join(__dirname, "../../../../docs/model-comparison/fixtures", n)), n);

  it("keeps every item of each section, not just the first", async () => {
    const one = extractDefinitionsAndInstructions(await served("served-1-rogs-only.docx"));
    expect(one.instructions).toContain("7. These Interrogatories are continuing");
    expect(one.instructions).not.toContain("DEFINITIONS");
    expect(one.definitions).toContain('G. "Person" means');
    expect(one.definitions).not.toContain("INTERROGATORY NO. 1");
    // "I. INTERROGATORIES" heading ends the definitions too
    const three = extractDefinitionsAndInstructions(await served("served-3-mixed.docx"));
    expect(three.definitions).toContain('F. "Document"');
    expect(three.definitions).not.toContain("INTERROGATORIES");
  });
});
