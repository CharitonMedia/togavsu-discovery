/**
 * Exhibit-stamped derivative generation (PRD discovery-doc-handling R4).
 *
 * Fires after a document is marked discoverable and a fresh exhibit number is
 * frozen (PATCH /api/documents/[id] producibility branch). Produces a
 * derivative FILE carrying the exhibit label and records its absolute path in
 * documents.exhibit_file_ref. This is never a new `documents` row (mirrors
 * saveAnalysisPdfDocument's ensureMatterFolder -> write -> row shape in
 * src/lib/discovery/analysis-pdf.ts, minus the row).
 *
 * The ORIGINAL FILE IS NEVER MODIFIED: documents.file_ref is only ever read
 * (resolveDocumentFilePath + readFile) here, never written. Only the new
 * derivative path is written, to exhibit_file_ref.
 *
 * Routing by type:
 *   - PDF: PDFDocument.load the source bytes, draw the sticker on page 1,
 *     save as a new derivative file.
 *   - Office word/excel/ppt (shouldConvertToPdf): convert to PDF first via
 *     convert-to-pdf.ts (LibreOffice-in-docker), then stamp that PDF exactly
 *     as above. If the converter is unavailable, log a warning and return
 *     null without throwing (the mark and exhibit number stand regardless).
 *   - Image: embed into a new one-page PDF sized to the image, then stamp.
 *   - Native / non-renderable (video, audio, .eml, anything else): stamping
 *     in-page isn't possible; copy the source bytes verbatim to a derivative
 *     whose filename carries the exhibit number.
 *
 * Idempotent: if exhibit_file_ref is already set, returns it unchanged (no
 * regeneration, no re-write) — UNLESS called with { force: true } (e.g. the
 * sticker template changed and staff want to re-stamp), in which case the
 * derivative is regenerated using the SAME exhibit_number/exhibit_ordinal
 * (never reassigned here; those are frozen by the PATCH producibility branch
 * / applyProducibility, not this module), the new derivative is written, and
 * the PREVIOUS derivative file is deleted once the new one is safely recorded
 * in exhibit_file_ref (the original file_ref is never touched either way).
 * Never throws: any failure along the way is logged and null is returned.
 */

import { PDFDocument, PDFPage, StandardFonts, rgb } from "pdf-lib";
import { readFile, writeFile, copyFile, unlink } from "fs/promises";
import { extname, join } from "path";
import { randomUUID } from "crypto";
import { eq } from "drizzle-orm";
import sharp from "sharp";
import { db, pool } from "@/lib/db";
import { documents, matters } from "@/lib/schema";
import { ensureMatterFolder } from "@/lib/matter-folder";
import { resolveDocumentFilePath } from "@/lib/portal/storage";
import { convertOfficeToPdf, shouldConvertToPdf } from "@/lib/portal/convert-to-pdf";

// Sticker layout: bottom-right of page 1, a small margin off the edge, a
// modest font, and a thin light box behind the text so it reads against any
// background without dominating the page.
const STICKER_MARGIN = 36; // pt (~0.5in)
const STICKER_FONT_SIZE = 11;
const STICKER_PAD_X = 6;
const STICKER_PAD_Y = 5;

const IMAGE_EXTENSIONS = new Set([".jpg", ".jpeg", ".png", ".gif", ".webp", ".bmp", ".tif", ".tiff"]);

function sanitizeBase(originalFileName: string): string {
  const withoutExt = originalFileName.replace(/\.[^./]+$/, "");
  const safe = withoutExt.replace(/[^a-zA-Z0-9._-]/g, "_").slice(0, 120);
  return safe || "document";
}

/** Draw the "EXHIBIT {number}" sticker, bottom-right, on the given page. */
async function drawExhibitSticker(pdf: PDFDocument, page: PDFPage, exhibitNumber: string): Promise<void> {
  const font = await pdf.embedFont(StandardFonts.HelveticaBold);
  const label = `EXHIBIT ${exhibitNumber}`;
  const size = STICKER_FONT_SIZE;
  const textWidth = font.widthOfTextAtSize(label, size);
  const boxW = textWidth + STICKER_PAD_X * 2;
  const boxH = size + STICKER_PAD_Y * 2;
  const { width } = page.getSize();
  const x = width - STICKER_MARGIN - boxW;
  const y = STICKER_MARGIN;

  page.drawRectangle({
    x,
    y,
    width: boxW,
    height: boxH,
    color: rgb(0.98, 0.97, 0.94),
    borderColor: rgb(0.55, 0.52, 0.45),
    borderWidth: 0.75,
  });
  page.drawText(label, {
    x: x + STICKER_PAD_X,
    y: y + STICKER_PAD_Y,
    size,
    font,
    color: rgb(0.2, 0.18, 0.15),
  });
}

/** Load an existing PDF's bytes, stamp page 1, return the saved bytes. */
async function stampExistingPdf(sourceBytes: Uint8Array, exhibitNumber: string): Promise<Uint8Array> {
  const pdf = await PDFDocument.load(sourceBytes);
  const page = pdf.getPages()[0];
  if (page) await drawExhibitSticker(pdf, page, exhibitNumber);
  return pdf.save();
}

/** Embed an image into a new one-page PDF sized to the image, then stamp it. */
async function stampedImagePdf(sourceBytes: Buffer, mimeType: string | null, exhibitNumber: string): Promise<Uint8Array> {
  const pdf = await PDFDocument.create();
  const mt = (mimeType || "").toLowerCase();
  const image = mt.includes("png")
    ? await pdf.embedPng(sourceBytes)
    : mt.includes("jpeg") || mt.includes("jpg")
      ? await pdf.embedJpg(sourceBytes)
      // Other image types (gif/webp/tiff/bmp/...): re-encode to PNG via sharp
      // (already a repo dependency, used the same way in convert-heic.ts)
      // then embed, so anything Sharp can decode still gets a stamped page.
      : await pdf.embedPng(await sharp(sourceBytes).png().toBuffer());
  const page = pdf.addPage([image.width, image.height]);
  page.drawImage(image, { x: 0, y: 0, width: image.width, height: image.height });
  await drawExhibitSticker(pdf, page, exhibitNumber);
  return pdf.save();
}

/**
 * Generate (or return the existing) stamped exhibit derivative for a
 * document. Returns the derivative's absolute path, or null if the document
 * isn't a discoverable-with-exhibit-number document, or if generation fails.
 * Never throws.
 *
 * opts.force (regenerate-exhibit route): regenerate even when exhibit_file_ref
 * is already set. The exhibit_number/exhibit_ordinal read from the row below
 * are never changed by this function in either mode — a forced regeneration
 * re-renders the sticker with that SAME number. Once the new derivative is
 * written and exhibit_file_ref is updated, the previous derivative file (if
 * any, and if its path differs from the new one) is deleted; the original
 * documents.file_ref is never deleted, forced or not.
 */
export async function generateExhibitDerivative(
  documentId: string,
  opts?: { force?: boolean },
): Promise<string | null> {
  const force = opts?.force === true;
  try {
    const [doc] = await db
      .select({
        id: documents.id,
        matterId: documents.matterId,
        fileRef: documents.fileRef,
        mimeType: documents.mimeType,
        originalFileName: documents.originalFileName,
        producibility: documents.producibility,
        exhibitNumber: documents.exhibitNumber,
        exhibitFileRef: documents.exhibitFileRef,
      })
      .from(documents)
      .where(eq(documents.id, documentId));

    if (!doc) return null;
    // Not (or no longer) discoverable, or no frozen number yet: nothing to do.
    if (doc.producibility !== "discoverable" || !doc.exhibitNumber) return null;
    // Idempotent unless forced: already generated once; do not regenerate.
    // exhibit_number/exhibit_ordinal are read above and never reassigned by
    // this function, so a forced regeneration below re-stamps with the exact
    // same number. previousExhibitFileRef is kept so the stale derivative
    // file can be removed once the new one is safely recorded (bottom of
    // this function) — it is never the original file_ref.
    const previousExhibitFileRef = doc.exhibitFileRef;
    if (previousExhibitFileRef && !force) return previousExhibitFileRef;

    const [matter] = await db
      .select({ internalNumber: matters.internalNumber })
      .from(matters)
      .where(eq(matters.id, doc.matterId));
    const folderKey = matter?.internalNumber || doc.matterId;

    // READ ONLY: resolve + read the source. file_ref itself is never written
    // anywhere in this module.
    const sourcePath = resolveDocumentFilePath(doc.fileRef);
    if (!sourcePath) {
      console.warn(`[exhibit-stamp] document ${documentId} has no servable file_ref; skipping`);
      return null;
    }
    const sourceBytes = await readFile(sourcePath);

    const matterDir = await ensureMatterFolder(folderKey);
    const uid = randomUUID().slice(0, 8);
    const safeBase = sanitizeBase(doc.originalFileName);
    const mime = (doc.mimeType || "").toLowerCase();
    const ext = extname(doc.originalFileName || "").toLowerCase();

    let derivativeBytes: Uint8Array | null = null;
    let derivativeExt = ext;

    if (mime === "application/pdf" || ext === ".pdf") {
      derivativeBytes = await stampExistingPdf(sourceBytes, doc.exhibitNumber);
      derivativeExt = ".pdf";
    } else if (shouldConvertToPdf({ mimeType: doc.mimeType, fileName: doc.originalFileName || "" })) {
      let convertedPath: string;
      try {
        convertedPath = await convertOfficeToPdf(sourcePath);
      } catch (err) {
        console.warn(`[exhibit-stamp] office->pdf conversion unavailable for document ${documentId}:`, err);
        return null;
      }
      const convertedBytes = await readFile(convertedPath);
      derivativeBytes = await stampExistingPdf(convertedBytes, doc.exhibitNumber);
      derivativeExt = ".pdf";
    } else if (mime.startsWith("image/") || (!mime && IMAGE_EXTENSIONS.has(ext))) {
      derivativeBytes = await stampedImagePdf(sourceBytes, doc.mimeType, doc.exhibitNumber);
      derivativeExt = ".pdf";
    }
    // else: native / non-renderable (video, audio, .eml, anything else) —
    // derivativeBytes stays null; fall through to the verbatim-copy branch
    // below so the derivative filename alone carries the exhibit number.

    const derivativeName = `${uid}-EXHIBIT-${doc.exhibitNumber}-${safeBase}${derivativeExt}`;
    const absPath = join(matterDir, derivativeName);

    if (derivativeBytes) {
      await writeFile(absPath, derivativeBytes);
    } else {
      // Native file: copy verbatim. Source is read, never touched.
      await copyFile(sourcePath, absPath);
    }

    await pool.query(
      `UPDATE documents SET exhibit_file_ref = $1, updated_at = NOW() WHERE id = $2`,
      [absPath, documentId],
    );

    // Forced regeneration only: the new derivative is written and recorded,
    // so the stale one can now be removed. Guarded on both "actually a
    // different path" and "not the original source file" — this module never
    // deletes documents.file_ref, forced or not. A deletion failure (e.g.
    // already missing on disk) is logged and does not affect the result: the
    // fresh derivative is already live in exhibit_file_ref either way.
    if (force && previousExhibitFileRef && previousExhibitFileRef !== absPath && previousExhibitFileRef !== sourcePath) {
      try {
        await unlink(previousExhibitFileRef);
      } catch (err) {
        console.warn(`[exhibit-stamp] failed to remove previous exhibit derivative for document ${documentId}:`, err);
      }
    }

    return absPath;
  } catch (err) {
    console.warn(`[exhibit-stamp] derivative generation failed for document ${documentId}:`, err);
    return null;
  }
}
