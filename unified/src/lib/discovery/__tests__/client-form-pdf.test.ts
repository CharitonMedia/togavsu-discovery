import { describe, expect, it, vi } from "vitest";

vi.mock("@/lib/db", () => ({ db: {}, pool: {} }));

import { PDFDocument } from "pdf-lib";
import { generateClientFormPdf } from "../client-form-pdf";

describe("generateClientFormPdf", () => {
  it("produces a parseable PDF titled for the client, wrapping long and odd text", async () => {
    const long = "Identify every person with knowledge of the facts alleged in the petition. ".repeat(40);
    const bytes = await generateClientFormPdf({
      clientName: "Pat Example",
      matterNumber: "2026-4619",
      documentTitle: "First Interrogatories",
      instructions: "Answer each question fully.\nUse extra pages if needed.",
      definitions: "\"You\" means Pat Example → and any agent.",
      questions: Array.from({ length: 30 }, (_, i) => ({
        questionNumber: String(i + 1),
        originalText: i === 0 ? long : `Original question ${i + 1}`,
        simplifiedText: i % 2 ? `Plain question ${i + 1} https://example.test/${"x".repeat(200)}` : null,
        validationHint: i === 2 ? "Include dates" : null,
      })),
    });
    expect(Buffer.from(bytes.slice(0, 5)).toString()).toBe("%PDF-");
    const doc = await PDFDocument.load(bytes);
    expect(doc.getTitle()).toBe("Discovery questions for Pat Example");
    expect(doc.getPageCount()).toBeGreaterThan(2);
  });
});
