/**
 * Discovery analysis PDF (PRD-discovery-port.md P0-8).
 *
 * Renders a processed discovery set's analysis to a PDF and files it as a
 * document on the matter: file under /mnt/storage/clients/<internal_number>/
 * plus a `documents` row. Uses the same pdf-lib approach as
 * meeting-prep-pdf.ts / invoice-pdf.ts. The legacy tool emitted analysis as a
 * note; in v3 the PDF document on the matter is the output of record.
 */

import { PDFDocument, StandardFonts, rgb, PDFPage, PDFFont } from "pdf-lib";
import { eq } from "drizzle-orm";
import { db } from "@/lib/db";
import { matters, discoverySets, discoveryQuestions, discoveryEntities } from "@/lib/schema";
import { fmtDate, todayInFirmZone } from "@/lib/format-datetime";
import { fileGeneratedDocument } from "@/lib/documents/file-generated-document";
import { getMatterClient } from "@/lib/discovery/matter-client";
import {
  CANDOR_LABEL,
  PASS_NAMES,
  contactOf,
  formatAddress,
  quoteOf,
  type OpposingAnalysis,
} from "@/lib/discovery/opposing-analysis";

/** "Q3" for a bare number; a label that already names its type ("Interrogatory 3") prints as-is. */
export const qLabel = (n: unknown) => (/^\d/.test(String(n)) ? `Q${n}` : String(n));

// --- Layout constants (letter). Writer helpers below are shared with client-form-pdf.ts ---


export const PAGE_W = 612;
export const PAGE_H = 792;
export const MARGIN_X = 50;
export const MARGIN_TOP = 56;
const MARGIN_BOTTOM = 56;
const BODY_SIZE = 10;
export const LINE_HEIGHT = 13.5;
const MAX_WIDTH = PAGE_W - MARGIN_X * 2;

type AnalysisData = OpposingAnalysis;

interface EntityLine {
  entityName: string;
  entityType: string | null;
  context: string | null;
  mentionCount: number | null;
  role?: string | null;
  firstMentionedIn?: string | null;
  contactInfo?: unknown;
  flags?: unknown;
}

const clip = (t: string, n = 600) => (t.length > n ? `${t.slice(0, n)}...` : t);

/** Stage 6: the six passes of an answers-received set, in order. */
function drawPasses(w: Writer, a: AnalysisData, entities: EntityLine[]): void {
  const grey = rgb(0.35, 0.35, 0.35);
  const failed = PASS_NAMES.filter((p) => a[p]?.status === "failed");
  if (a.overall_assessment) {
    drawHeading(w, "Summary");
    drawText(w, a.overall_assessment);
  }
  for (const p of failed) drawText(w, `${p} pass failed: ${a[p]?.error ?? "unknown error"}`, { color: rgb(0.6, 0.1, 0.1) });

  drawHeading(w, "1. Split: questions and answers");
  for (const i of a.split?.items ?? []) {
    ensureRoom(w, 3);
    drawText(w, `${qLabel(i.number)}`, { font: w.bold });
    drawText(w, clip(i.question), { indent: 14 });
    if (!i.combined) drawText(w, `Answer: ${clip(i.answer || "(none)")}`, { indent: 14, font: w.oblique });
    w.y -= 4;
  }

  const inv = a.inventory?.items ?? [];
  drawHeading(w, "2. Inventory");
  if (inv.length) {
    const n = (st: string) => inv.filter((i) => i.state === st).length;
    drawText(w, `${n("answered")} answered, ${n("objected")} objected, ${n("blank")} blank`, { color: grey });
  }
  for (const i of inv) {
    ensureRoom(w, 2);
    drawText(w, `${qLabel(i.question_number)}  [${i.state}]  ${i.answer_summary}`);
    if (i.objection) drawText(w, `Objection (${i.objection.grounds}): ${i.objection.text}`, { indent: 14, font: w.oblique });
  }

  drawHeading(w, "3. People");
  for (const e of entities) {
    ensureRoom(w, 3);
    const c = contactOf(e);
    drawText(w, `${e.entityName}${e.role ? ` (${e.role})` : ""}${e.firstMentionedIn ? `  ${qLabel(e.firstMentionedIn)}` : ""}`, { font: w.bold });
    if (e.context) drawText(w, e.context, { indent: 14 });
    const q = quoteOf(e);
    if (q) drawText(w, `"${q}"`, { indent: 14, font: w.oblique });
    const contact = [formatAddress(c.address), c.phone, c.email].filter(Boolean).join("  |  ");
    if (contact) drawText(w, contact, { indent: 14, color: grey });
  }
  for (const f of a.people?.conflictFlags ?? []) drawText(w, `Conflict check: ${f.description}`, { color: rgb(0.6, 0.1, 0.1) });

  const suff = a.sufficiency?.items ?? [];
  const short = suff.filter((s) => !s.meets_call);
  drawHeading(w, "4. Sufficiency: deficiencies");
  if (suff.length) drawText(w, `${suff.length - short.length} of ${suff.length} answers meet the call of the question.`, { color: grey });
  for (const s of short) {
    ensureRoom(w, 2);
    drawText(w, `${qLabel(s.question_number)}  [${s.completeness}]`, { font: w.bold });
    if (s.missing) drawText(w, `Missing: ${s.missing}`, { indent: 14 });
    if (s.why) drawText(w, s.why, { indent: 14, color: grey });
  }

  drawHeading(w, "5. Consistency: conflicts between answers");
  for (const c of a.consistency?.items ?? []) {
    ensureRoom(w, 3);
    drawText(w, `[${c.kind}] ${c.description}`, { font: w.bold });
    drawText(w, `${qLabel(c.a.question_number)}: "${c.a.quote}"`, { indent: 14, font: w.oblique });
    drawText(w, `${qLabel(c.b.question_number)}: "${c.b.quote}"`, { indent: 14, font: w.oblique });
  }

  drawHeading(w, `6. Candor (${CANDOR_LABEL})`);
  drawText(w, `${CANDOR_LABEL}. For the firm only; never part of an outgoing document.`, { font: w.oblique, color: rgb(0.6, 0.1, 0.1) });
  for (const c of a.candor?.items ?? []) {
    ensureRoom(w, 2);
    drawText(w, `${qLabel(c.question_number)}: "${c.quote}"`, { font: w.oblique });
    drawText(w, c.reason, { indent: 14 });
  }
}

export interface Writer {
  pdf: PDFDocument;
  page: PDFPage;
  y: number;
  font: PDFFont;
  bold: PDFFont;
  oblique: PDFFont;
}

function newPage(w: Writer): void {
  w.page = w.pdf.addPage([PAGE_W, PAGE_H]);
  w.y = PAGE_H - MARGIN_TOP;
}

export function ensureRoom(w: Writer, lines = 1): void {
  if (w.y - lines * LINE_HEIGHT < MARGIN_BOTTOM) newPage(w);
}

const charsets = new WeakMap<PDFFont, Set<number>>();

/** Standard fonts are WinAnsi-only; pdf-lib throws on anything else, so swap it for "?". */
export function toFontSafe(text: string, font: PDFFont): string {
  let set = charsets.get(font);
  if (!set) charsets.set(font, (set = new Set(font.getCharacterSet())));
  let out = "";
  for (const ch of text.replace(/\t/g, "    ").replace(/\r/g, "")) {
    out += ch === "\n" || set.has(ch.codePointAt(0)!) ? ch : "?";
  }
  return out;
}

export function wrap(text: string, font: PDFFont, size: number, maxWidth: number): string[] {
  const out: string[] = [];
  for (const para of toFontSafe(text || "", font).split(/\n/)) {
    const words = para.split(/\s+/).filter(Boolean);
    if (words.length === 0) {
      out.push("");
      continue;
    }
    let line = "";
    for (const word of words) {
      const probe = line ? `${line} ${word}` : word;
      if (font.widthOfTextAtSize(probe, size) <= maxWidth) {
        line = probe;
      } else {
        if (line) out.push(line);
        line = word;
        // A single token wider than the line (long URL, account number): hard-break it.
        while (font.widthOfTextAtSize(line, size) > maxWidth && line.length > 1) {
          let cut = line.length - 1;
          while (cut > 1 && font.widthOfTextAtSize(line.slice(0, cut), size) > maxWidth) cut--;
          out.push(line.slice(0, cut));
          line = line.slice(cut);
        }
      }
    }
    if (line) out.push(line);
  }
  return out;
}

export function drawText(w: Writer, text: string, opts?: { font?: PDFFont; size?: number; indent?: number; color?: ReturnType<typeof rgb> }): void {
  const font = opts?.font ?? w.font;
  const size = opts?.size ?? BODY_SIZE;
  const indent = opts?.indent ?? 0;
  for (const line of wrap(text, font, size, MAX_WIDTH - indent)) {
    ensureRoom(w);
    w.page.drawText(line, {
      x: MARGIN_X + indent,
      y: w.y,
      size,
      font,
      color: opts?.color ?? rgb(0.15, 0.15, 0.15),
    });
    w.y -= LINE_HEIGHT;
  }
}

export function drawHeading(w: Writer, text: string): void {
  ensureRoom(w, 3);
  w.y -= 8;
  w.page.drawText(toFontSafe(text.toUpperCase(), w.bold), {
    x: MARGIN_X,
    y: w.y,
    size: 11,
    font: w.bold,
    color: rgb(0.1, 0.1, 0.1),
  });
  w.y -= 4;
  w.page.drawLine({
    start: { x: MARGIN_X, y: w.y },
    end: { x: PAGE_W - MARGIN_X, y: w.y },
    thickness: 0.8,
    color: rgb(0.3, 0.3, 0.3),
  });
  w.y -= LINE_HEIGHT;
}

export async function generateAnalysisPdf(args: {
  setTitle: string;
  matterName: string;
  internalNumber: string | null;
  setType: string;
  discoveryType: string | null;
  servingParty: string | null;
  analysis: AnalysisData;
  questions: Array<{
    questionNumber: string;
    simplifiedText: string | null;
    originalText: string;
    isObjectionable: boolean | null;
    objectionGrounds: string | null;
    objectionText: string | null;
  }>;
  entities: EntityLine[];
}): Promise<Uint8Array> {
  const pdf = await PDFDocument.create();
  const font = await pdf.embedFont(StandardFonts.Helvetica);
  const bold = await pdf.embedFont(StandardFonts.HelveticaBold);
  const oblique = await pdf.embedFont(StandardFonts.HelveticaOblique);
  const w: Writer = { pdf, page: pdf.addPage([PAGE_W, PAGE_H]), y: PAGE_H - MARGIN_TOP, font, bold, oblique };

  // Title block
  w.page.drawText("DISCOVERY ANALYSIS", { x: MARGIN_X, y: w.y, size: 16, font: bold, color: rgb(0.1, 0.1, 0.1) });
  w.y -= 20;
  drawText(w, args.setTitle, { font: bold, size: 12 });
  drawText(
    w,
    `Matter: ${args.matterName}${args.internalNumber ? ` (${args.internalNumber})` : ""}`,
    { size: 9, color: rgb(0.35, 0.35, 0.35) },
  );
  drawText(
    w,
    `Type: ${args.discoveryType ?? args.setType}${args.servingParty ? `  |  From: ${args.servingParty}` : ""}  |  Generated: ${fmtDate(new Date())} — NLF Discovery Tool`,
    { size: 9, color: rgb(0.35, 0.35, 0.35) },
  );

  const a = args.analysis ?? {};

  // Answers received, Stage 6 shape: the six passes replace the legacy sections below.
  if (a.split) {
    drawText(w, `INTERNAL WORK PRODUCT: contains ${CANDOR_LABEL.toLowerCase()} material`, { font: bold, size: 9, color: rgb(0.6, 0.1, 0.1) });
    drawPasses(w, a, args.entities);
    return pdf.save();
  }

  if (a.overall_assessment) {
    drawHeading(w, "Overall Assessment");
    drawText(w, a.overall_assessment);
  }

  if (a.disclosures?.length) {
    drawHeading(w, "Disclosure Inventory");
    for (const d of a.disclosures) {
      ensureRoom(w, 2);
      drawText(w, `${qLabel(d.question_number)}  [${d.completeness}]`, { font: bold });
      drawText(w, d.summary, { indent: 14 });
      w.y -= 4;
    }
  }

  if (a.objections?.length) {
    drawHeading(w, "Objection Inventory");
    for (const o of a.objections) {
      ensureRoom(w, 2);
      drawText(w, `${qLabel(o.question_number)} — ${o.grounds}`, { font: bold });
      drawText(w, o.text, { indent: 14, font: oblique });
      w.y -= 4;
    }
  }

  if (a.flags?.length) {
    drawHeading(w, "Flags");
    for (const f of a.flags) {
      ensureRoom(w, 2);
      drawText(
        w,
        `${f.type.toUpperCase()}${f.related_questions?.length ? `  (Q: ${f.related_questions.join(", ")})` : ""}`,
        { font: bold },
      );
      drawText(w, f.description, { indent: 14 });
      w.y -= 4;
    }
  }

  // questions_to_client sets: list extracted questions + objection candidates
  if (args.questions.length) {
    drawHeading(w, "Questions & Objection Candidates");
    for (const q of args.questions) {
      ensureRoom(w, 2);
      drawText(w, `${qLabel(q.questionNumber)}${q.isObjectionable ? "  [OBJECTION CANDIDATE]" : ""}`, { font: bold });
      drawText(w, q.simplifiedText || q.originalText, { indent: 14 });
      if (q.isObjectionable && (q.objectionGrounds || q.objectionText)) {
        drawText(w, `Objection${q.objectionGrounds ? ` (${q.objectionGrounds})` : ""}: ${q.objectionText ?? ""}`, {
          indent: 14,
          font: oblique,
          color: rgb(0.45, 0.2, 0.1),
        });
      }
      w.y -= 4;
    }
  }

  if (args.entities.length) {
    drawHeading(w, "Named Entities");
    for (const e of args.entities) {
      ensureRoom(w);
      drawText(
        w,
        `${e.entityName}${e.entityType ? ` (${e.entityType})` : ""}${e.mentionCount && e.mentionCount > 1 ? ` — ${e.mentionCount} mentions` : ""}${e.context ? ` — ${e.context}` : ""}`,
        { indent: 4 },
      );
    }
  }

  return pdf.save();
}

/**
 * Render the set's analysis PDF and file it on the matter:
 * file under the matter folder + documents row (+ doc_generated event).
 * Returns the new document id, or null if the set/matter cannot be resolved.
 */
export async function saveAnalysisPdfDocument(setId: string): Promise<string | null> {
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
      simplifiedText: discoveryQuestions.simplifiedText,
      originalText: discoveryQuestions.originalText,
      isObjectionable: discoveryQuestions.isObjectionable,
      objectionGrounds: discoveryQuestions.objectionGrounds,
      objectionText: discoveryQuestions.objectionText,
      sortOrder: discoveryQuestions.sortOrder,
    })
    .from(discoveryQuestions)
    .where(eq(discoveryQuestions.discoverySetId, setId));
  questions.sort((x, y) => x.sortOrder - y.sortOrder);

  const entities = await db
    .select({
      entityName: discoveryEntities.entityName,
      entityType: discoveryEntities.entityType,
      context: discoveryEntities.context,
      mentionCount: discoveryEntities.mentionCount,
      role: discoveryEntities.role,
      firstMentionedIn: discoveryEntities.firstMentionedIn,
      contactInfo: discoveryEntities.contactInfo,
      flags: discoveryEntities.flags,
    })
    .from(discoveryEntities)
    .where(eq(discoveryEntities.discoverySetId, setId));

  const setTitle = set.documentTitle || set.sourceFilename;
  const bytes = await generateAnalysisPdf({
    setTitle,
    matterName: matter.name,
    internalNumber: matter.internalNumber,
    setType: set.setType,
    discoveryType: set.discoveryTypeOverride ?? set.discoveryType,
    servingParty: set.servingParty,
    analysis: (set.analysis ?? {}) as Parameters<typeof generateAnalysisPdf>[0]["analysis"],
    questions,
    entities,
  });
  const buffer = Buffer.from(bytes);

  // Naming convention: clientname-matter-docname-status.ext, flat matter folder.
  const clientName = (await getMatterClient(matter.id))?.fullName || matter.name;
  const slug = (t: string) => t.toLowerCase().replace(/[^a-z0-9]+/g, "-").replace(/^-+|-+$/g, "").slice(0, 60);
  const { documentId } = await fileGeneratedDocument({
    matterId: matter.id,
    buffer,
    fileName: `${slug(clientName)}-${matter.internalNumber || matter.id}-discovery-analysis-${todayInFirmZone()}-final.pdf`,
    mimeType: "application/pdf",
    displayName: `Discovery Analysis — ${setTitle}`,
    source: "discovery_analysis",
    description: `AI discovery analysis for set ${setId} (${set.setType})`,
    eventNote: `Discovery analysis PDF generated (${setTitle})`,
  });
  return documentId;
}
