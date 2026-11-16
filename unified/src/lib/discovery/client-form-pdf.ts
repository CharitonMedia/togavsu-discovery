/**
 * "Discovery questions for <client>" PDF (PRD-rogs-rfp section 5.2).
 *
 * Generated from the staff-reviewed set and filed on the matter when staff click
 * "Approved for client". Same pdf-lib Writer helpers and filing block as
 * analysis-pdf.ts. A re-approval files a new documents row whose
 * parent_document_id points at the previous form (documents versioning).
 */

import { stripLeadingHeading } from "./strip-heading";
import { questionLabel } from "@/lib/discovery-set-type";
import { PDFDocument, StandardFonts, rgb } from "pdf-lib";
import { asc, eq } from "drizzle-orm";
import { db } from "@/lib/db";
import { matters, discoverySets, discoveryQuestions } from "@/lib/schema";
import { fileGeneratedDocument } from "@/lib/documents/file-generated-document";
import { todayInFirmZone } from "@/lib/format-datetime";
import { getMatterClient } from "@/lib/discovery/matter-client";
import {
  PAGE_W,
  PAGE_H,
  MARGIN_X,
  MARGIN_TOP,
  LINE_HEIGHT,
  type Writer,
  ensureRoom,
  drawText,
  drawHeading,
} from "@/lib/discovery/analysis-pdf";

const ANSWER_LINES = 4;
const GREY = rgb(0.35, 0.35, 0.35);

export interface ClientFormData {
  clientName: string;
  matterNumber: string | null;
  documentTitle: string | null;
  instructions: string | null;
  definitions: string | null;
  questions: Array<{
    questionNumber: string;
    questionType?: string | null;
    originalText: string;
    simplifiedText: string | null;
    validationHint: string | null;
  }>;
}

export function clientFormTitle(clientName: string): string {
  return `Discovery questions for ${clientName}`;
}


export async function generateClientFormPdf(data: ClientFormData): Promise<Uint8Array> {
  const pdf = await PDFDocument.create();
  pdf.setTitle(clientFormTitle(data.clientName));
  const font = await pdf.embedFont(StandardFonts.Helvetica);
  const bold = await pdf.embedFont(StandardFonts.HelveticaBold);
  const oblique = await pdf.embedFont(StandardFonts.HelveticaOblique);
  const w: Writer = { pdf, page: pdf.addPage([PAGE_W, PAGE_H]), y: PAGE_H - MARGIN_TOP, font, bold, oblique };

  drawText(w, clientFormTitle(data.clientName), { font: bold, size: 16 });
  w.y -= 6;
  if (data.matterNumber) drawText(w, `Matter ${data.matterNumber}`, { size: 9, color: GREY });
  if (data.documentTitle) drawText(w, data.documentTitle, { size: 9, color: GREY });

  if (data.instructions?.trim()) {
    drawHeading(w, "Instructions");
    drawText(w, stripLeadingHeading(data.instructions, "instructions"));
  }
  if (data.definitions?.trim()) {
    drawHeading(w, "Definitions");
    drawText(w, stripLeadingHeading(data.definitions, "definitions"));
  }

  drawHeading(w, "Questions");
  for (const q of data.questions) {
    ensureRoom(w, 3 + ANSWER_LINES);
    drawText(w, questionLabel(q.questionNumber, q.questionType), { font: bold });
    drawText(w, (q.simplifiedText?.trim() || q.originalText).trim(), { indent: 14 });
    if (q.validationHint?.trim()) {
      drawText(w, `Hint: ${q.validationHint.trim()}`, { indent: 14, font: oblique, color: GREY });
    }
    w.y -= 4;
    for (let i = 0; i < ANSWER_LINES; i++) {
      ensureRoom(w, 2);
      w.y -= LINE_HEIGHT * 1.4;
      w.page.drawLine({
        start: { x: MARGIN_X + 14, y: w.y },
        end: { x: PAGE_W - MARGIN_X, y: w.y },
        thickness: 0.5,
        color: rgb(0.6, 0.6, 0.6),
      });
    }
    w.y -= LINE_HEIGHT * 1.5;
  }

  return pdf.save();
}

const slug = (s: string) =>
  s.toLowerCase().replace(/[^a-z0-9]+/g, "-").replace(/^-+|-+$/g, "").slice(0, 60);

/**
 * Render the set's client form and file it on the matter (file in the matter
 * folder + documents row + doc_uploaded event). Returns the document id, or
 * null if the set/matter cannot be resolved.
 */
export async function fileClientFormPdf(setId: string, parentDocumentId: string | null): Promise<string | null> {
  const [set] = await db.select().from(discoverySets).where(eq(discoverySets.id, setId));
  if (!set) return null;
  const [matter] = await db
    .select({ id: matters.id, name: matters.name, internalNumber: matters.internalNumber })
    .from(matters)
    .where(eq(matters.id, set.matterId));
  if (!matter) return null;

  const questions = await db
    .select({
      questionNumber: discoveryQuestions.questionNumber,
      questionType: discoveryQuestions.questionType,
      originalText: discoveryQuestions.originalText,
      simplifiedText: discoveryQuestions.simplifiedText,
      validationHint: discoveryQuestions.validationHint,
    })
    .from(discoveryQuestions)
    .where(eq(discoveryQuestions.discoverySetId, setId))
    .orderBy(asc(discoveryQuestions.sortOrder), asc(discoveryQuestions.createdAt));

  const clientName = (await getMatterClient(matter.id))?.fullName || matter.name;
  const buffer = Buffer.from(
    await generateClientFormPdf({
      clientName,
      matterNumber: matter.internalNumber,
      documentTitle: set.documentTitle || set.sourceFilename,
      instructions: set.extractedInstructions,
      definitions: set.extractedDefinitions,
      questions,
    }),
  );

  // Naming convention: clientname-matter-docname-status.ext, flat matter folder.
  const folderKey = matter.internalNumber || matter.id;
  const { documentId } = await fileGeneratedDocument({
    matterId: matter.id,
    buffer,
    fileName: `${slug(clientName)}-${folderKey}-discovery-questions-${todayInFirmZone()}-approved.pdf`,
    mimeType: "application/pdf",
    displayName: clientFormTitle(clientName),
    source: "discovery_client_form",
    description: `Client question form for discovery set ${setId}`,
    parentDocumentId,
    eventNote: `${clientFormTitle(clientName)} filed on approval`,
  });

  return documentId;
}
