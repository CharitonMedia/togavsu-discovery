import mammoth from "mammoth";
import { execSync, execFileSync } from "child_process";
import { writeFileSync, unlinkSync, mkdtempSync, rmSync, readdirSync, readFileSync } from "fs";
import { convertDocument } from "@/lib/convert/wordcraft";
import { join } from "path";
import { tmpdir } from "os";
import { randomUUID } from "crypto";
import { callModel } from "./model-provider";

const PDF_TO_MARKDOWN_PROMPT = `Convert the PDF to clean, well-structured Markdown. Follow these rules strictly:

1. Output ONLY the markdown content — no commentary, no preamble, no "here is the document" text
2. Preserve all headings with appropriate Markdown heading levels (# ## ### etc.)
3. Preserve exact question/interrogatory numbers and answer text
4. Preserve numbered lists, bullet lists, and sub-items (a, b, c, i, ii, etc.)
5. Preserve bold, italic, and other text emphasis
6. Preserve tables using Markdown table syntax
7. Do NOT summarize — transcribe the full document faithfully
8. Do NOT wrap the output in a code block or markdown fence
9. Use --- between major document sections
10. For signatures, dates, and notary blocks, preserve the text content`;

/** Max page count sent through the vision path in a single model call. */
const VISION_MAX_PAGES = 30;

/**
 * Parse a document (PDF or DOCX) into markdown text.
 *
 * v3 port: born-digital PDFs use pdftotext; image-based (scanned) PDFs go
 * through the provider's vision path (rendered pages -> Grok), which the
 * Fernandez parity runs showed reads scans with far higher fidelity than
 * tesseract OCR (qc-discovery-stage-2.md). Very large scans fall back to
 * ocrmypdf + pdftotext. The legacy Claude CLI fallback is gone (P0-2).
 * DOCX files use mammoth for raw text extraction.
 */
export async function parseDocument(
  buffer: Buffer,
  filename: string,
): Promise<string> {
  const ext = filename.toLowerCase().split(".").pop();

  if (ext === "pdf") {
    return convertPdf(buffer, filename);
  }

  if (ext === "docx" || ext === "doc") {
    return parseWord(buffer, ext);
  }

  throw new Error(
    `Unsupported file type: .${ext}. Supported: PDF, DOCX, DOC`,
  );
}

/** mammoth first; .doc, a mammoth throw, or empty .docx text goes through convertDocument(..., "docx"). */
async function parseWord(buffer: Buffer, ext: string): Promise<string> {
  if (ext === "docx") {
    try {
      const r = await mammoth.extractRawText({ buffer });
      if (r.value.trim()) return r.value;
    } catch (err) {
      console.warn(`[DISCOVERY] mammoth failed, converting: ${(err as Error).message}`);
    }
  }
  const dir = mkdtempSync(join(tmpdir(), "discovery-word-"));
  try {
    const src = join(dir, `source.${ext}`);
    writeFileSync(src, buffer);
    const { outPath } = await convertDocument(src, "docx", { outPath: join(dir, "converted.docx") });
    const r = await mammoth.extractRawText({ buffer: readFileSync(outPath) });
    return r.value;
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
}

async function convertPdf(
  buffer: Buffer,
  filename: string,
): Promise<string> {
  const tmpId = randomUUID();
  const tmpPdf = join("/tmp", `discovery-${tmpId}.pdf`);
  const tmpOcr = join("/tmp", `discovery-${tmpId}-ocr.pdf`);

  try {
    writeFileSync(tmpPdf, buffer);

    let pageCount = 10;
    try {
      const pdfinfo = execSync(`pdfinfo "${tmpPdf}" 2>/dev/null`, { encoding: "utf-8" });
      const match = pdfinfo.match(/Pages:\s+(\d+)/);
      if (match) pageCount = parseInt(match[1], 10);
    } catch {}
    console.log(`[DISCOVERY] PDF "${filename}" has ${pageCount} pages`);

    // Step 1: Try pdftotext on the original (works for digital PDFs)
    let text = "";
    try {
      text = execSync(`pdftotext -layout "${tmpPdf}" -`, {
        encoding: "utf-8",
        timeout: 30_000,
      }).trim();
    } catch {}

    if (text.length >= 200) {
      console.log(`[DISCOVERY] Digital text extraction yielded ${text.length} chars — no OCR needed`);
      return text;
    }

    // Step 2: Image-based PDF. Vision path for normal-sized documents.
    if (pageCount <= VISION_MAX_PAGES) {
      console.log(`[DISCOVERY] Image-based PDF — vision pass over ${pageCount} pages`);
      const markdown = await visionMarkdown(tmpPdf);
      if (markdown && markdown.trim().length >= 50) {
        return markdown.trim();
      }
      console.warn(`[DISCOVERY] Vision pass returned insufficient content — falling back to OCR`);
    }

    // Step 3: Large scans (or vision shortfall): ocrmypdf + pdftotext.
    try {
      execSync(`ocrmypdf --skip-text --output-type pdf "${tmpPdf}" "${tmpOcr}"`, {
        timeout: 300_000, // 5 min max for very large docs
      });
      text = execSync(`pdftotext -layout "${tmpOcr}" -`, {
        encoding: "utf-8",
        timeout: 30_000,
      }).trim();
      console.log(`[DISCOVERY] OCR + pdftotext yielded ${text.length} chars`);
    } catch (err) {
      console.error(`[DISCOVERY] OCR failed:`, err);
    }

    if (text.length >= 200) {
      return text;
    }

    throw new Error(
      "PDF conversion returned insufficient content. " +
        "The document may be blank or too low quality to read. " +
        "Please try uploading a clearer scan or a Word document.",
    );
  } finally {
    try { unlinkSync(tmpPdf); } catch {}
    try { unlinkSync(tmpOcr); } catch {}
  }
}

/**
 * Render the PDF's pages and have the model transcribe them to markdown.
 * Page images are temp-rendered and removed before the call returns.
 */
async function visionMarkdown(pdfPath: string): Promise<string> {
  let pages: Buffer[];
  const tmp = mkdtempSync(join(tmpdir(), "discovery-vision-"));
  try {
    execFileSync("pdftoppm", ["-png", "-r", "200", pdfPath, join(tmp, "pg")], {
      timeout: 120_000,
    });
    pages = readdirSync(tmp)
      .filter((f) => f.endsWith(".png"))
      .sort()
      .map((p) => readFileSync(join(tmp, p)));
  } finally {
    rmSync(tmp, { recursive: true, force: true });
  }

  return callModel({
    systemPrompt: PDF_TO_MARKDOWN_PROMPT,
    userPrompt:
      "The attached images are the scanned pages of the PDF, in order. " +
      "Read them and convert the full document per the rules above. " +
      "If discovery items (interrogatories, requests for production, requests for admission) are presented " +
      "without numbers (e.g. 'Interrogatory: <topic>'), number them sequentially in document order. Each item " +
      "MUST begin on its own line as plain text — 'INTERROGATORY NO. <n>:', 'REQUEST NO. <n>:', or " +
      "'ADMISSION NO. <n>:' — with NO markdown heading markers (#) on that line. If the document already " +
      "numbers its items, preserve the original numbers exactly.",
    images: pages.map((data) => ({ data, mimeType: "image/png" as const })),
    timeoutMs: 300_000,
    purpose: "discovery.parse",
  });
}

// Section ends at the next heading (optionally "I."-numbered) or end of input. Not `$`: under the `m` flag it
// matches every line end, so the section stopped at the first blank line (item 1 only).
export function extractDefinitionsAndInstructions(text: string): {
  definitions: string | null;
  instructions: string | null;
} {
  const definitionPatterns = [
    /(?:^|\n)(?:#{1,3}\s*)?(?:DEFINITIONS?|DEFINED TERMS)[:\s]*\n([\s\S]*?)(?=\n(?:#{1,3}\s*)?(?:[IVX]+\.\s+)?(?:INSTRUCTIONS?|INTERROGATOR|REQUEST|(?![\s\S])))/im,
    /(?:^|\n)(?:For purposes? of (?:these|this) .+?, the following (?:terms|definitions)[\s\S]*?)(?=\n(?:#{1,3}\s*)?(?:INSTRUCTIONS?|INTERROGATOR|REQUEST))/im,
  ];

  const instructionPatterns = [
    /(?:^|\n)(?:#{1,3}\s*)?(?:INSTRUCTIONS?|PRELIMINARY INSTRUCTIONS?|GENERAL INSTRUCTIONS?)[:\s]*\n([\s\S]*?)(?=\n(?:#{1,3}\s*)?(?:[IVX]+\.\s+)?(?:INTERROGATOR|REQUEST|DEFINITIONS?|(?![\s\S])))/im,
    /(?:^|\n)(?:You are instructed[\s\S]*?)(?=\n(?:#{1,3}\s*)?(?:INTERROGATOR|REQUEST))/im,
  ];

  let definitions: string | null = null;
  let instructions: string | null = null;

  for (const pattern of definitionPatterns) {
    const match = `${text}\n`.match(pattern);
    if (match) {
      definitions = match[0].trim();
      break;
    }
  }

  for (const pattern of instructionPatterns) {
    const match = `${text}\n`.match(pattern);
    if (match) {
      instructions = match[0].trim();
      break;
    }
  }

  return { definitions, instructions };
}
