/**
 * Outgoing documents from an answers-received set (PRD-rogs-rfp-discovery
 * section 9): motion to compel, Golden Rule letter, people export (CSV + PDF).
 * Each is filed to the matter with fileGeneratedDocument. Inputs come only from
 * split / inventory / sufficiency / discovery_entities: candor never reaches
 * anything here.
 */

import { execFile } from "child_process";
import { readFile, unlink } from "fs/promises";
import { join } from "path";
import { tmpdir } from "os";
import { randomUUID } from "crypto";
import { asc, eq } from "drizzle-orm";
import { PDFDocument, StandardFonts, rgb } from "pdf-lib";
import { db } from "@/lib/db";
import { discoverySets, discoveryEntities, matters } from "@/lib/schema";
import { getCaptionData, type CaptionData } from "@/lib/discovery/caption-data";
import { fileGeneratedDocument } from "@/lib/documents/file-generated-document";
import { fmtMonthLongDate, todayInFirmZone } from "@/lib/format-datetime";
import { generateMotionToCompel } from "@/lib/discovery/generate-motion";
import { PAGE_W, PAGE_H, MARGIN_X, MARGIN_TOP, drawHeading, drawText, qLabel, type Writer } from "@/lib/discovery/analysis-pdf";
import {
  contactOf,
  formatAddress,
  letterItems,
  motionSections,
  peopleCsv,
  quoteOf,
  type OpposingAnalysis,
} from "@/lib/discovery/opposing-analysis";

const DOCX = "application/vnd.openxmlformats-officedocument.wordprocessingml.document";
const BLANK = "________";

const slug = (s: string) => s.toLowerCase().replace(/[^a-z0-9]+/g, "-").replace(/^-+|-+$/g, "").slice(0, 60);

type SetRow = typeof discoverySets.$inferSelect;

export class OutputError extends Error {
  constructor(message: string, public status = 400) {
    super(message);
  }
}

async function loadSet(matterId: string, setId: string): Promise<{ set: SetRow; analysis: OpposingAnalysis }> {
  const [set] = await db.select().from(discoverySets).where(eq(discoverySets.id, setId));
  if (!set || set.matterId !== matterId) throw new OutputError("Discovery set not found", 404);
  if (set.setType !== "opposing_answers") throw new OutputError("Only answers-received sets have these outputs");
  const analysis = (set.analysis ?? null) as OpposingAnalysis | null;
  if (!analysis?.split) throw new OutputError("No analysis available; process the set first");
  return { set, analysis };
}

/** clientname-matter-docname-date-status.ext (naming convention). */
async function outName(matterId: string, clientName: string, doc: string, status: string, ext: string): Promise<string> {
  const [m] = await db.select({ internalNumber: matters.internalNumber }).from(matters).where(eq(matters.id, matterId));
  return `${slug(clientName) || "client"}-${m?.internalNumber || matterId}-${doc}-${todayInFirmZone()}-${status}.${ext}`;
}

const clientOnTop = (c: CaptionData) => !c.clientRole || c.clientRole === "Petitioner" || c.clientRole === "Plaintiff";

function requestLabel(discoveryType: string | null): string {
  if (discoveryType === "interrogatories") return "Interrogatory No.";
  if (discoveryType === "rfp") return "Request for Production No.";
  return "Request No.";
}

function discoveryWords(discoveryType: string | null): string {
  if (discoveryType === "interrogatories") return "our interrogatories";
  if (discoveryType === "rfp") return "our requests for production";
  if (discoveryType === "mixed") return "our interrogatories and requests for production";
  return "our discovery requests";
}

// --- Motion to compel ---

export async function draftMotion(matterId: string, setId: string, staffId: string | null) {
  const { set, analysis } = await loadSet(matterId, setId);
  const sections = motionSections(analysis);
  if (sections.deficiencies.length === 0 && sections.objections.length === 0) {
    throw new OutputError("No objections or deficient answers to compel");
  }
  const c = await getCaptionData(matterId);
  const discoveryType = set.discoveryTypeOverride || set.discoveryType || "interrogatories";
  const { buffer } = await generateMotionToCompel({
    county: c.county,
    caseNumber: c.caseNumber,
    clientName: c.clientName,
    clientRole: c.clientRole,
    opposingName: c.opposingName,
    opposingRole: c.opposingRole,
    clientOnTop: clientOnTop(c),
    firm: c.firm,
    documentTitle: set.documentTitle || set.sourceFilename,
    discoveryType,
    ...sections,
  });
  const { documentId } = await fileGeneratedDocument({
    matterId,
    buffer,
    fileName: await outName(matterId, c.clientName, "motion-to-compel", "draft", "docx"),
    mimeType: DOCX,
    displayName: `Motion to Compel (draft) — ${set.documentTitle || set.sourceFilename}`,
    source: "discovery_motion_to_compel",
    docTypeSlug: "motion",
    description: `Drafted from discovery set ${setId}`,
    uploadedByStaffId: staffId,
  });
  return {
    documentId,
    buffer,
    caption: c,
    deficiencyCount: sections.deficiencies.length,
    objectionCount: sections.objections.length,
  };
}

// --- Golden Rule letter ---

const LETTER_SCRIPT = join(process.cwd(), "src/lib/discovery/golden-rule-letter.py");
const LETTER_TEMPLATE = join(process.cwd(), "templates/golden-rule-letter.docx");

function runLetterPy(payload: object): Promise<void> {
  return new Promise((resolve, reject) => {
    const proc = execFile("python3", [LETTER_SCRIPT, "fill"], { timeout: 30_000 }, (err, stdout, stderr) => {
      if (err) return reject(new Error(`Golden Rule letter failed: ${stderr || err.message}`));
      try {
        if (JSON.parse(stdout).success) return resolve();
      } catch {
        /* fall through */
      }
      reject(new Error(`Invalid output from letter generator: ${stdout}`));
    });
    proc.stdin?.end(JSON.stringify(payload));
  });
}

/** The letter's fields: pure, so the tests can see exactly what goes out. */
export function letterPayload(c: CaptionData, discoveryType: string | null, analysis: OpposingAnalysis) {
  const items = letterItems(analysis);
  const counsel = c.opposingCounsel;
  const [top, bottom] = clientOnTop(c) ? [c.clientName, c.opposingName] : [c.opposingName, c.clientName];
  const label = requestLabel(discoveryType);
  return {
    fields: {
      date: fmtMonthLongDate(new Date()),
      via: counsel?.email
        ? `Via Email: ${counsel.email}, and First Class Mail Postage Prepaid`
        : "Via First Class Mail Postage Prepaid",
      recipient: counsel
        ? `${counsel.name}\n${counsel.address ?? "[Opposing counsel address: add before sending]"}`
        : "[Opposing counsel name and address: add before sending]",
      re_line: `${top || BLANK} v. ${bottom || BLANK}`,
      case_number: c.caseNumber || BLANK,
      salutation: counsel?.name || "Counsel",
      discovery_title: discoveryWords(discoveryType),
    },
    items: items.map((i) => ({
      // "Interrogatory 1" already names its type; a bare number gets the prefix.
      label: /^\d/.test(i.question_number) ? `${label} ${i.question_number}` : i.question_number,
      question: i.question_text,
      problem: i.problem === "unanswered" ? "Not answered." : `Incomplete: ${i.missing}`,
    })),
  };
}

export async function draftGoldenRuleLetter(matterId: string, setId: string, staffId: string | null) {
  const { set, analysis } = await loadSet(matterId, setId);
  if (letterItems(analysis).length === 0) throw new OutputError("No unanswered or incomplete answers to list");
  const c = await getCaptionData(matterId);
  const outputPath = join(tmpdir(), `golden-rule-${randomUUID()}.docx`);
  const payload = letterPayload(c, set.discoveryTypeOverride || set.discoveryType, analysis);
  await runLetterPy({ ...payload, templatePath: LETTER_TEMPLATE, outputPath });
  const buffer = await readFile(outputPath);
  unlink(outputPath).catch(() => {});
  const { documentId } = await fileGeneratedDocument({
    matterId,
    buffer,
    fileName: await outName(matterId, c.clientName, "golden-rule-letter", "draft", "docx"),
    mimeType: DOCX,
    displayName: `Golden Rule letter (draft) — ${set.documentTitle || set.sourceFilename}`,
    source: "discovery_golden_rule_letter",
    docTypeSlug: "correspondence",
    description: `Drafted from discovery set ${setId}`,
    uploadedByStaffId: staffId,
  });
  return { documentId, itemCount: payload.items.length, counselOnFile: !!c.opposingCounsel };
}

// --- People export (interview scheduling) ---

export async function exportPeople(matterId: string, setId: string, staffId: string | null) {
  const { set } = await loadSet(matterId, setId);
  const rows = await db
    .select()
    .from(discoveryEntities)
    .where(eq(discoveryEntities.discoverySetId, setId))
    .orderBy(asc(discoveryEntities.entityName));
  const people = rows.filter((r) => r.entityType === "person");
  if (people.length === 0) throw new OutputError("No people found in this set");

  const c = await getCaptionData(matterId);
  const title = set.documentTitle || set.sourceFilename;

  const csv = await fileGeneratedDocument({
    matterId,
    buffer: Buffer.from(peopleCsv(people), "utf-8"),
    fileName: await outName(matterId, c.clientName, "discovery-people", "final", "csv"),
    mimeType: "text/csv",
    displayName: `People named in discovery answers (CSV) — ${title}`,
    source: "discovery_people_export",
    uploadedByStaffId: staffId,
  });

  const pdf = await PDFDocument.create();
  const w: Writer = {
    pdf,
    page: pdf.addPage([PAGE_W, PAGE_H]),
    y: PAGE_H - MARGIN_TOP,
    font: await pdf.embedFont(StandardFonts.Helvetica),
    bold: await pdf.embedFont(StandardFonts.HelveticaBold),
    oblique: await pdf.embedFont(StandardFonts.HelveticaOblique),
  };
  w.page.drawText("PEOPLE TO INTERVIEW", { x: MARGIN_X, y: w.y, size: 16, font: w.bold });
  w.y -= 20;
  drawText(w, `${title}  |  ${c.clientName}  |  ${fmtMonthLongDate(new Date())}`, { size: 9, color: rgb(0.35, 0.35, 0.35) });
  drawHeading(w, `${people.length} people`);
  for (const p of people) {
    const ci = contactOf(p);
    drawText(w, `${p.entityName}${p.role ? ` (${p.role})` : ""}${p.firstMentionedIn ? `  ${qLabel(p.firstMentionedIn)}` : ""}`, { font: w.bold });
    if (p.context) drawText(w, p.context, { indent: 14 });
    if (quoteOf(p)) drawText(w, `"${quoteOf(p)}"`, { indent: 14, font: w.oblique });
    drawText(w, [formatAddress(ci.address), ci.phone, ci.email].filter(Boolean).join("  |  ") || "No contact information given", {
      indent: 14,
      color: rgb(0.35, 0.35, 0.35),
    });
    w.y -= 4;
  }
  const pdfDoc = await fileGeneratedDocument({
    matterId,
    buffer: Buffer.from(await pdf.save()),
    fileName: await outName(matterId, c.clientName, "discovery-people", "final", "pdf"),
    mimeType: "application/pdf",
    displayName: `People named in discovery answers (PDF) — ${title}`,
    source: "discovery_people_export",
    uploadedByStaffId: staffId,
  });
  return { csvDocumentId: csv.documentId, pdfDocumentId: pdfDoc.documentId, count: people.length };
}
