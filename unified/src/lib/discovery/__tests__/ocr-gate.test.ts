import { describe, it, expect, vi } from "vitest";
import { runOcrGate, type OcrGateDeps } from "../ocr-gate";

function makeDeps(overrides: Partial<OcrGateDeps> = {}): OcrGateDeps {
  return {
    extractTextPdf: vi
      .fn<OcrGateDeps["extractTextPdf"]>()
      .mockResolvedValue({ text: "", pageCount: 1 }),
    extractTextDocx: vi.fn<OcrGateDeps["extractTextDocx"]>().mockResolvedValue(""),
    ocrPdf: vi
      .fn<OcrGateDeps["ocrPdf"]>()
      .mockResolvedValue({ text: "", meanConfidence: 0 }),
    writeSidecar: vi
      .fn<OcrGateDeps["writeSidecar"]>()
      .mockImplementation(async (p) => `${p}.ocr.txt`),
    ...overrides,
  };
}

describe("runOcrGate", () => {
  it("skips OCR for text-rich PDFs (>= 100 chars/page)", async () => {
    const deps = makeDeps({
      extractTextPdf: vi.fn().mockResolvedValue({
        text: "x".repeat(5000),
        pageCount: 3,
      }),
    });

    const result = await runOcrGate("/tmp/rich.pdf", deps);

    expect(result.skipped).toBe(true);
    expect(result.needsHumanReview).toBe(false);
    expect(result.sidecarPath).toBeNull();
    expect(result.reason).toMatch(/text-rich PDF/);
    expect(deps.ocrPdf).not.toHaveBeenCalled();
    expect(deps.writeSidecar).not.toHaveBeenCalled();
  });

  it("runs OCR for image-only PDFs (< 100 chars/page) and writes sidecar", async () => {
    const deps = makeDeps({
      extractTextPdf: vi.fn().mockResolvedValue({
        text: "x".repeat(50),
        pageCount: 2,
      }),
      ocrPdf: vi.fn().mockResolvedValue({
        text: "Scanned content recognized by OCR.",
        meanConfidence: 88,
      }),
    });

    const result = await runOcrGate("/tmp/scan.pdf", deps);

    expect(result.skipped).toBe(false);
    expect(result.needsHumanReview).toBe(false);
    expect(result.sidecarPath).toBe("/tmp/scan.pdf.ocr.txt");
    expect(deps.ocrPdf).toHaveBeenCalledOnce();
    expect(deps.writeSidecar).toHaveBeenCalledWith(
      "/tmp/scan.pdf",
      "Scanned content recognized by OCR.",
    );
  });

  it("flags low-confidence OCR output for human review", async () => {
    const deps = makeDeps({
      extractTextPdf: vi.fn().mockResolvedValue({ text: "", pageCount: 1 }),
      ocrPdf: vi.fn().mockResolvedValue({
        text: "blurry gibberish",
        meanConfidence: 32,
      }),
    });

    const result = await runOcrGate("/tmp/blurry.pdf", deps);

    expect(result.needsHumanReview).toBe(true);
    expect(result.sidecarPath).toBe("/tmp/blurry.pdf.ocr.txt");
    expect(result.reason).toMatch(/flagged for review/);
  });

  it("does not throw on OCR failure; flags needs_human_review", async () => {
    const deps = makeDeps({
      extractTextPdf: vi.fn().mockResolvedValue({ text: "", pageCount: 1 }),
      ocrPdf: vi.fn().mockRejectedValue(new Error("tesseract crashed")),
    });

    await expect(runOcrGate("/tmp/bad.pdf", deps)).resolves.toMatchObject({
      needsHumanReview: true,
      sidecarPath: null,
      skipped: false,
      reason: expect.stringContaining("tesseract crashed"),
    });
    expect(deps.writeSidecar).not.toHaveBeenCalled();
  });

  it("does not throw on pdftotext failure; flags needs_human_review", async () => {
    const deps = makeDeps({
      extractTextPdf: vi.fn().mockRejectedValue(new Error("pdftotext exit 1: bad xref")),
    });

    await expect(runOcrGate("/tmp/corrupt.pdf", deps)).resolves.toMatchObject({
      needsHumanReview: true,
      sidecarPath: null,
      skipped: false,
    });
    expect(deps.ocrPdf).not.toHaveBeenCalled();
  });

  it("extracts docx text and skips OCR when sufficient content", async () => {
    const deps = makeDeps({
      extractTextDocx: vi.fn().mockResolvedValue("Letter body with plenty of content. ".repeat(10)),
    });

    const result = await runOcrGate("/tmp/letter.docx", deps);

    expect(result.skipped).toBe(true);
    expect(result.needsHumanReview).toBe(false);
    expect(result.sidecarPath).toBeNull();
    expect(deps.ocrPdf).not.toHaveBeenCalled();
  });

  it("flags docx with < MIN_CHARS_PER_PAGE content for human review", async () => {
    const deps = makeDeps({
      extractTextDocx: vi.fn().mockResolvedValue("tiny"),
    });

    const result = await runOcrGate("/tmp/empty.docx", deps);

    expect(result.needsHumanReview).toBe(true);
    expect(result.skipped).toBe(false);
    expect(result.sidecarPath).toBeNull();
  });

  it("bypasses OCR gate for unsupported file types", async () => {
    const deps = makeDeps();

    const result = await runOcrGate("/tmp/photo.jpg", deps);

    expect(result.skipped).toBe(true);
    expect(result.needsHumanReview).toBe(false);
    expect(result.reason).toMatch(/bypasses OCR gate/);
    expect(deps.extractTextPdf).not.toHaveBeenCalled();
    expect(deps.extractTextDocx).not.toHaveBeenCalled();
    expect(deps.ocrPdf).not.toHaveBeenCalled();
  });
});
