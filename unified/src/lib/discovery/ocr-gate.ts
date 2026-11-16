/**
 * OCR gate — pre-processing step that runs on every file before any Tier 1 agent.
 * Spec: docs/DISCOVERY-PROCESSING-SPEC.md §3, DISCOVERY-STORAGE-SPEC.md §8.
 *
 * Behavior:
 *   - PDF: extract text with pdftotext. If < MIN_CHARS_PER_PAGE chars per page,
 *     treat as image-based and run Tesseract (via pdftoppm → tesseract per page).
 *   - DOCX: extract text with mammoth. If < MIN_CHARS_PER_PAGE chars total,
 *     flag for human review (no Tesseract fallback for docx).
 *   - Other types: bypass the gate entirely; agents consume the file directly.
 *   - OCR failure never throws — we return needs_human_review=true and continue.
 *   - Sidecar path: `${filePath}.ocr.txt` written atomically alongside the source.
 *   - Original file is never modified.
 *
 * Dependencies (pdftotext, pdftoppm, tesseract) are injected via OcrGateDeps
 * so unit tests don't need real binaries or real PDFs.
 */

import { promises as fs } from "fs";
import { spawn } from "child_process";
import { join, dirname, basename, extname } from "path";
import { randomUUID } from "crypto";

const MIN_CHARS_PER_PAGE = 100;
const MIN_OCR_CONFIDENCE = 60;
const SUBPROC_TIMEOUT_MS = 120_000;

export interface OcrGateResult {
  sidecarPath: string | null;
  needsHumanReview: boolean;
  skipped: boolean;
  reason: string;
}

export interface PdfExtract {
  text: string;
  pageCount: number;
}

export interface OcrExtract {
  text: string;
  meanConfidence: number;
}

export interface OcrGateDeps {
  extractTextPdf: (filePath: string) => Promise<PdfExtract>;
  extractTextDocx: (filePath: string) => Promise<string>;
  ocrPdf: (filePath: string) => Promise<OcrExtract>;
  writeSidecar: (filePath: string, content: string) => Promise<string>;
}

interface SubprocResult {
  stdout: Buffer;
  stderr: string;
  code: number | null;
}

function runSubproc(cmd: string, args: string[], timeoutMs: number): Promise<SubprocResult> {
  return new Promise((resolve, reject) => {
    const proc = spawn(cmd, args, { stdio: ["ignore", "pipe", "pipe"] });
    const stdout: Buffer[] = [];
    const stderr: string[] = [];
    const timer = setTimeout(() => {
      proc.kill("SIGKILL");
    }, timeoutMs);
    proc.stdout.on("data", (chunk) => stdout.push(Buffer.from(chunk)));
    proc.stderr.on("data", (chunk) => stderr.push(chunk.toString("utf-8")));
    proc.on("error", (err) => {
      clearTimeout(timer);
      reject(err);
    });
    proc.on("close", (code) => {
      clearTimeout(timer);
      resolve({ stdout: Buffer.concat(stdout), stderr: stderr.join(""), code });
    });
  });
}

async function defaultExtractPdf(filePath: string): Promise<PdfExtract> {
  const res = await runSubproc("pdftotext", ["-layout", filePath, "-"], SUBPROC_TIMEOUT_MS);
  if (res.code !== 0) {
    throw new Error(`pdftotext exit ${res.code}: ${res.stderr.slice(0, 500)}`);
  }
  const text = res.stdout.toString("utf-8");
  // pdftotext emits a form feed (\f) between pages.
  const pageCount = Math.max(1, text.split("\f").length - 1);
  return { text, pageCount };
}

async function defaultExtractDocx(filePath: string): Promise<string> {
  const mammoth = await import("mammoth");
  const buf = await fs.readFile(filePath);
  const { value } = await mammoth.extractRawText({ buffer: buf });
  return value;
}

async function defaultOcrPdf(filePath: string): Promise<OcrExtract> {
  const tmpDir = join("/tmp", `ocr-${randomUUID()}`);
  await fs.mkdir(tmpDir, { recursive: true });
  try {
    const prefix = join(tmpDir, "page");
    const raster = await runSubproc(
      "pdftoppm",
      ["-r", "300", "-png", filePath, prefix],
      SUBPROC_TIMEOUT_MS,
    );
    if (raster.code !== 0) {
      throw new Error(`pdftoppm exit ${raster.code}: ${raster.stderr.slice(0, 500)}`);
    }
    const pages = (await fs.readdir(tmpDir)).filter((f) => f.endsWith(".png")).sort();
    const texts: string[] = [];
    const confidences: number[] = [];
    for (const f of pages) {
      const pngPath = join(tmpDir, f);
      const outBase = pngPath.replace(/\.png$/, "");
      const tesseract = await runSubproc(
        "tesseract",
        [pngPath, outBase, "-l", "eng"],
        SUBPROC_TIMEOUT_MS,
      );
      if (tesseract.code !== 0) {
        throw new Error(`tesseract exit ${tesseract.code} on ${f}: ${tesseract.stderr.slice(0, 500)}`);
      }
      texts.push(await fs.readFile(`${outBase}.txt`, "utf-8"));
      const tsv = await runSubproc(
        "tesseract",
        [pngPath, "stdout", "-l", "eng", "tsv"],
        SUBPROC_TIMEOUT_MS,
      );
      if (tsv.code === 0) {
        const lines = tsv.stdout.toString("utf-8").split("\n").slice(1);
        for (const line of lines) {
          const parts = line.split("\t");
          if (parts.length >= 11) {
            const conf = parseInt(parts[10], 10);
            if (!Number.isNaN(conf) && conf >= 0) confidences.push(conf);
          }
        }
      }
    }
    const meanConfidence =
      confidences.length > 0
        ? confidences.reduce((a, b) => a + b, 0) / confidences.length
        : 0;
    return { text: texts.join("\f\n"), meanConfidence };
  } finally {
    await fs.rm(tmpDir, { recursive: true, force: true }).catch(() => undefined);
  }
}

async function defaultWriteSidecar(filePath: string, content: string): Promise<string> {
  const target = `${filePath}.ocr.txt`;
  const tmp = join(dirname(target), `.${basename(target)}.tmp.${randomUUID()}`);
  await fs.writeFile(tmp, content, "utf-8");
  await fs.rename(tmp, target);
  return target;
}

export const defaultOcrGateDeps: OcrGateDeps = {
  extractTextPdf: defaultExtractPdf,
  extractTextDocx: defaultExtractDocx,
  ocrPdf: defaultOcrPdf,
  writeSidecar: defaultWriteSidecar,
};

export async function runOcrGate(
  filePath: string,
  deps: OcrGateDeps = defaultOcrGateDeps,
): Promise<OcrGateResult> {
  const ext = extname(filePath).toLowerCase();

  if (ext === ".pdf") {
    let extracted: PdfExtract;
    try {
      extracted = await deps.extractTextPdf(filePath);
    } catch (err) {
      return {
        sidecarPath: null,
        needsHumanReview: true,
        skipped: false,
        reason: `pdftotext failed — flagged for review: ${(err as Error).message}`,
      };
    }

    const charsPerPage = extracted.text.length / extracted.pageCount;
    if (charsPerPage >= MIN_CHARS_PER_PAGE) {
      return {
        sidecarPath: null,
        needsHumanReview: false,
        skipped: true,
        reason: `text-rich PDF (${Math.round(charsPerPage)} chars/page, threshold ${MIN_CHARS_PER_PAGE})`,
      };
    }

    try {
      const ocr = await deps.ocrPdf(filePath);
      const sidecarPath = await deps.writeSidecar(filePath, ocr.text);
      const needsHumanReview =
        ocr.meanConfidence < MIN_OCR_CONFIDENCE || ocr.text.trim().length < 10;
      return {
        sidecarPath,
        needsHumanReview,
        skipped: false,
        reason: needsHumanReview
          ? `OCR ran (mean confidence ${ocr.meanConfidence.toFixed(1)}) — flagged for review`
          : `OCR ran (mean confidence ${ocr.meanConfidence.toFixed(1)})`,
      };
    } catch (err) {
      return {
        sidecarPath: null,
        needsHumanReview: true,
        skipped: false,
        reason: `OCR failed — flagged for review: ${(err as Error).message}`,
      };
    }
  }

  if (ext === ".docx") {
    try {
      const text = await deps.extractTextDocx(filePath);
      if (text.length < MIN_CHARS_PER_PAGE) {
        return {
          sidecarPath: null,
          needsHumanReview: true,
          skipped: false,
          reason: `DOCX yielded ${text.length} chars (< ${MIN_CHARS_PER_PAGE}) — flagged for review`,
        };
      }
      return {
        sidecarPath: null,
        needsHumanReview: false,
        skipped: true,
        reason: `DOCX text extraction (${text.length} chars)`,
      };
    } catch (err) {
      return {
        sidecarPath: null,
        needsHumanReview: true,
        skipped: false,
        reason: `DOCX extraction failed — flagged for review: ${(err as Error).message}`,
      };
    }
  }

  return {
    sidecarPath: null,
    needsHumanReview: false,
    skipped: true,
    reason: `file type ${ext || "<none>"} bypasses OCR gate`,
  };
}
