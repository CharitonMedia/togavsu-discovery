/**
 * Discovery response DOCX (PRD-rogs-rfp section 8).
 *
 * buildResponseDocx is pure (data in, DOCX bytes out) so tests can read the
 * XML; loadExportInput gathers the data; exportAndFileResponse files the
 * result on the matter (fileGeneratedDocument) so it opens in the DOCX editor.
 *
 * - Answers: latest firm version (discovery_firm_answers), else the client's.
 * - Supplemental mode: only questions with discovery_supplements rows; the
 *   firm's reviewed text (firm_text), else the client's text.
 * - Caption, signature block and certificate of service come from the firm's
 *   DocForge components (doc_components circuit-court-caption,
 *   pleading-signature-block, cos-efile-counsel), HTML converted to docx
 *   paragraphs with their {{tokens}} resolved from CaptionData + firm settings.
 * - Party role comes from matters.client_position (or a per-export override);
 *   it is never defaulted.
 * - Privilege log (Rule 56.01(b)(6)) follows as Exhibit A when the set has claims.
 */

import {
  Document,
  Paragraph,
  Table,
  TableRow,
  TableCell,
  TextRun,
  AlignmentType,
  BorderStyle,
  Footer,
  PageNumber,
  WidthType,
  convertInchesToTwip,
  Packer,
} from "docx";
import { asc, eq } from "drizzle-orm";
import { db, pool } from "@/lib/db";
import { discoverySets, discoveryQuestions, matters } from "@/lib/schema";
import { latestFirmAnswers } from "@/lib/discovery/firm-review";
import { getPrivilegeLog, type PrivilegeLogRow } from "@/lib/discovery/privilege-log";
import { getCaptionData, courtTypeWords, type CaptionData } from "@/lib/discovery/caption-data";
import { getFirmSettings, type FirmSettings } from "@/lib/firm-settings";
import { componentBodyBySlug } from "@/lib/documents/templates-store";
import { fileGeneratedDocument } from "@/lib/documents/file-generated-document";
import { todayInFirmZone } from "@/lib/format-datetime";
import { answerText } from "@/lib/discovery-set-type";

const FONT = "Times New Roman";
const SIZE = 24; // half-points: 12pt
const DOUBLE = 480;
const SINGLE = 240;
export const DOCX_MIME = "application/vnd.openxmlformats-officedocument.wordprocessingml.document";

export type ExportMode = "response" | "supplemental";

export type ExportQuestion = {
  number: string;
  type: string | null;
  text: string;
  answer: string | null;
  objection: string | null;
  privileged: boolean;
};

export type ExportInput = {
  mode: ExportMode;
  documentTitle: string;
  caption: CaptionData;
  firm: FirmSettings;
  /** YYYY-MM-DD, firm zone */
  filingDate: string;
  questions: ExportQuestion[];
  privilegeLog: PrivilegeLogRow[];
  components: { caption: string; signature: string; certificate: string };
};

// ---------------------------------------------------------------- wording

/** "Answers" / "Responses" / "Answers and Responses" by question types. */
function responseNoun(questions: ExportQuestion[]): string {
  const rfp = questions.some((q) => q.type === "rfp");
  const rog = questions.some((q) => q.type !== "rfp");
  return rfp && rog ? "Answers and Responses" : rfp ? "Responses" : "Answers";
}

/** Display name: "Answers to interrogatories — <set title>" (supplemental prefixed). */
export function exportDisplayName(mode: ExportMode, types: (string | null)[], setTitle: string): string {
  const rfp = types.some((t) => t === "rfp");
  const rog = types.some((t) => t !== "rfp");
  const what = rfp && rog ? "interrogatories and requests for production" : rfp ? "requests for production" : "interrogatories";
  const lead = rfp && !rog ? "Responses" : "Answers";
  return mode === "supplemental" ? `Supplemental ${lead.toLowerCase()} to ${what} — ${setTitle}` : `${lead} to ${what} — ${setTitle}`;
}

/** "29th day of October, 2026" (DocForge token filing_date_long). */
export function filingDateLong(ymd: string): string {
  const [y, m, d] = ymd.split("-").map(Number);
  const v = d % 100;
  const suffix = ["th", "st", "nd", "rd"][(v - 20) % 10] ?? ["th", "st", "nd", "rd"][v] ?? "th";
  const month = new Date(Date.UTC(y, m - 1, 1)).toLocaleString("en-US", { month: "long", timeZone: "UTC" });
  return `${d}${suffix} day of ${month}, ${y}`;
}

function questionLabel(q: ExportQuestion): string {
  return `${q.type === "rfp" ? "REQUEST FOR PRODUCTION" : "INTERROGATORY"} NO. ${q.number}`;
}

// ---------------------------------------------------------------- tokens

const BLANK = "__________";

function tokenMap(input: ExportInput): Record<string, string> {
  const { caption: c, firm: f } = input;
  const courtWords = /^IN THE (.+?) COURT OF/.exec(c.courtLine)?.[1] ?? courtTypeWords(null);
  return {
    matter_court_type: courtWords,
    matter_county: c.county ?? BLANK,
    matter_case_number: c.caseNumber ?? BLANK,
    matter_client_position: c.clientRole ?? BLANK,
    client_full_name: c.clientName,
    opposing_party_full_name: c.opposingName ?? BLANK,
    opposing_party_role: c.opposingRole ?? BLANK,
    attorney_for_role: c.clientRole ?? BLANK,
    attorney_name: f.attorneyName,
    attorney_bar_number: f.barNumberMo,
    firm_name: f.firmName,
    firm_address_line_1: f.addressLine1,
    firm_address_line_2: f.addressLine2,
    firm_city: f.city,
    firm_state: f.stateCode,
    firm_zip: f.zip,
    firm_phone: f.phone,
    firm_fax: f.fax,
    firm_email: f.email,
    filing_date_long: filingDateLong(input.filingDate),
    document_title: input.documentTitle,
  };
}

const decode = (s: string) =>
  s
    .replace(/&nbsp;/g, " ")
    .replace(/&lt;/g, "<")
    .replace(/&gt;/g, ">")
    .replace(/&quot;/g, '"')
    .replace(/&#39;|&apos;/g, "'")
    .replace(/&amp;/g, "&");

/**
 * Resolve one line. A line whose every token resolved empty is dropped
 * (e.g. "{{firm_fax}} - fax" when the firm has no fax). Unknown tokens stay
 * visible as {{token}} so a missing mapping is noticed in review.
 */
function resolveLine(line: string, tokens: Record<string, string>): string | null {
  let total = 0;
  let empty = 0;
  const out = line.replace(/\{\{\s*([a-z0-9_]+)\s*\}\}/g, (m, k: string) => {
    if (!(k in tokens)) return m;
    total++;
    const v = tokens[k] ?? "";
    if (!v.trim()) empty++;
    return v;
  });
  if (total > 0 && empty === total) return null;
  const text = out.replace(/\s+/g, " ").trim();
  return text || null;
}

// ---------------------------------------------------------------- HTML -> docx

/** indentLeft applies to every block, or only to blocks with a class in indentOnly. */
type BlockStyle = { indentLeft?: number; indentOnly?: string[]; spacing?: number };

/** Leaf <p>/<div> blocks (no nested p/div) as [class, inner html]. */
function leafBlocks(html: string): Array<[string, string]> {
  const out: Array<[string, string]> = [];
  const re = /<(p|div)\b([^>]*)>((?:(?!<(?:p|div)\b)[\s\S])*?)<\/\1>/gi;
  for (const m of html.matchAll(re)) {
    const cls = /class="([^"]*)"/.exec(m[2])?.[1] ?? "";
    out.push([cls, m[3]]);
  }
  return out;
}

const CENTER_BOLD = new Set(["court", "state", "cos-title", "title"]);
const UPPER = new Set(["court", "state", "cos-title"]);

function blockToParagraph(cls: string, inner: string, tokens: Record<string, string>, style: BlockStyle): Paragraph | null {
  const classes = cls.split(/\s+/);
  const lines = inner
    .split(/<br\s*\/?>/i)
    .map((l) => resolveLine(decode(l.replace(/<[^>]+>/g, "")), tokens))
    .filter((l): l is string => l !== null);
  if (lines.length === 0) return null;
  const centered = classes.some((c) => CENTER_BOLD.has(c));
  const upper = classes.some((c) => UPPER.has(c));
  const indent = style.indentLeft && (!style.indentOnly || classes.some((c) => style.indentOnly!.includes(c)));
  return new Paragraph({
    alignment: centered ? AlignmentType.CENTER : AlignmentType.LEFT,
    spacing: { line: style.spacing ?? SINGLE, after: style.spacing === DOUBLE ? 0 : 120 },
    keepNext: centered,
    indent: centered || !indent ? undefined : { left: style.indentLeft },
    children: lines.map(
      (l, i) => new TextRun({ text: upper ? l.toUpperCase() : l, font: FONT, size: SIZE, bold: centered, break: i ? 1 : 0 }),
    ),
  });
}

const NO_BORDER = { style: BorderStyle.NONE, size: 0, color: "FFFFFF" };

/** Convert a DocForge component body to docx blocks; <table> rows become a borderless table. */
export function htmlToDocx(html: string, tokens: Record<string, string>, style: BlockStyle = {}): (Paragraph | Table)[] {
  const out: (Paragraph | Table)[] = [];
  const parts = html.split(/(<table\b[\s\S]*?<\/table>)/i);
  for (const part of parts) {
    if (/^<table\b/i.test(part)) {
      const rows = [...part.matchAll(/<tr\b[^>]*>([\s\S]*?)<\/tr>/gi)].map((tr) => {
        const cells = [...tr[1].matchAll(/<td\b([^>]*)>([\s\S]*?)<\/td>/gi)];
        return new TableRow({
          children: cells.map((td, i) => {
            const blocks = leafBlocks(td[2]);
            const paras = (blocks.length ? blocks : [["", td[2]] as [string, string]])
              .map(([cls, inner]) => blockToParagraph(cls, inner, tokens, { spacing: SINGLE }))
              .filter((p): p is Paragraph => p !== null);
            return new TableCell({
              width: { size: i === 0 ? 60 : 40, type: WidthType.PERCENTAGE },
              borders: {
                top: NO_BORDER,
                bottom: NO_BORDER,
                left: NO_BORDER,
                right: i === 0 && cells.length > 1 ? { style: BorderStyle.SINGLE, size: 6, color: "000000" } : NO_BORDER,
              },
              margins: { left: i ? convertInchesToTwip(0.2) : 0 },
              children: paras.length ? paras : [new Paragraph({})],
            });
          }),
        });
      });
      if (rows.length) out.push(new Table({ width: { size: 100, type: WidthType.PERCENTAGE }, rows }));
      continue;
    }
    for (const [cls, inner] of leafBlocks(part)) {
      const p = blockToParagraph(cls, inner, tokens, style);
      if (p) out.push(p);
    }
  }
  return out;
}

// ---------------------------------------------------------------- body

function para(runs: TextRun[], opts: { align?: (typeof AlignmentType)[keyof typeof AlignmentType] } = {}): Paragraph {
  return new Paragraph({ alignment: opts.align, spacing: { line: DOUBLE }, children: runs });
}
const run = (text: string, bold = false) => new TextRun({ text, font: FONT, size: SIZE, bold });
/** Multi-line text as runs with line breaks (docx ignores "\n" inside a run). */
const lines = (text: string) =>
  text.split(/\r?\n/).map((t, i) => new TextRun({ text: t, font: FONT, size: SIZE, break: i ? 1 : 0 }));
const blank = () => new Paragraph({ spacing: { line: SINGLE }, children: [] });

function privilegeExhibit(rows: PrivilegeLogRow[]): (Paragraph | Table)[] {
  const header = ["Request No.", "Date", "Author", "Recipients", "Privilege type", "Basis", "Description"];
  const small = (text: string, bold = false) =>
    new Paragraph({ spacing: { line: SINGLE }, children: [new TextRun({ text, font: FONT, size: 20, bold })] });
  const widths = [10, 11, 12, 13, 12, 17, 25]; // percent; description gets the room
  const cell = (text: string, i: number, bold = false) =>
    new TableCell({ width: { size: widths[i], type: WidthType.PERCENTAGE }, children: [small(text, bold)] });
  return [
    new Paragraph({
      pageBreakBefore: true,
      alignment: AlignmentType.CENTER,
      spacing: { line: SINGLE, after: 240 },
      children: [run("Exhibit A: Privilege Log", true)],
    }),
    new Table({
      width: { size: 100, type: WidthType.PERCENTAGE },
      rows: [
        new TableRow({ tableHeader: true, children: header.map((h, i) => cell(h, i, true)) }),
        ...rows.map(
          (r) =>
            new TableRow({
              children: [
                `${r.questionType === "rfp" ? "RFP" : "Interrogatory"} ${r.questionNumber}`,
                r.withheldDate ?? "",
                r.author ?? "",
                r.recipients ?? "",
                r.privType.replace(/_/g, " "),
                r.basis,
                r.description,
              ].map((t, i) => cell(t, i)),
            }),
        ),
      ],
    }),
  ];
}

/** Pure builder: ExportInput -> DOCX bytes. */
export async function buildResponseDocx(input: ExportInput): Promise<Buffer> {
  const { mode, caption: c, questions } = input;
  if (!c.clientRole) throw new Error("client_position_required");
  const tokens = tokenMap(input);
  const supplemental = mode === "supplemental";
  const noun = responseNoun(questions);
  const title = `${supplemental ? "Supplemental " : ""}${noun} to ${input.documentTitle}`;
  const withPrivilege = !supplemental && input.privilegeLog.length > 0;

  const children: (Paragraph | Table)[] = [];
  children.push(...htmlToDocx(input.components.caption, tokens));
  children.push(blank());
  children.push(para([run(title.toUpperCase(), true)], { align: AlignmentType.CENTER }));
  children.push(
    para([
      run("\tCOMES NOW "),
      run(`${c.clientRole} ${c.clientName}`, true),
      run(
        supplemental
          ? `, by and through undersigned counsel, and pursuant to Rule 56.01(e) supplements ${c.clientRole}'s answers to ${input.documentTitle} as follows:`
          : `, by and through undersigned counsel, and for ${c.clientRole}'s ${noun} to ${input.documentTitle}, states as follows:`,
      ),
    ]),
  );

  for (const q of questions) {
    children.push(para([run(`\t${questionLabel(q)}:  `, true), ...lines(q.text)]));
    if (!supplemental && q.objection) {
      children.push(para([run("\tOBJECTION: ", true), ...lines(q.objection)]));
      children.push(para([run(`\tSubject to and without waiving the foregoing objection, ${c.clientRole} states:`)]));
    }
    children.push(
      para([run(supplemental ? "\tSUPPLEMENTAL ANSWER: " : "\tANSWER: ", true), ...lines(q.answer?.trim() || "[NO ANSWER PROVIDED]")]),
    );
    if (withPrivilege && q.privileged) {
      children.push(
        para([run("\tInformation responsive to this request is withheld under a claim of privilege; see Exhibit A, Privilege Log.")]),
      );
    }
  }

  children.push(blank());
  children.push(...htmlToDocx(input.components.signature, tokens, { indentLeft: convertInchesToTwip(3.25) }));
  children.push(blank());
  children.push(...htmlToDocx(input.components.certificate, tokens, {
      indentLeft: convertInchesToTwip(3.25),
      indentOnly: ["signature-line", "attorney-name"],
    }));
  if (withPrivilege) children.push(...privilegeExhibit(input.privilegeLog));

  const doc = new Document({
    styles: { default: { document: { run: { font: FONT, size: SIZE } } } },
    sections: [
      {
        properties: {
          page: {
            // docx defaults to A4; Missouri filings are US Letter.
            size: { width: convertInchesToTwip(8.5), height: convertInchesToTwip(11) },
            margin: {
              top: convertInchesToTwip(1),
              right: convertInchesToTwip(1),
              bottom: convertInchesToTwip(1),
              left: convertInchesToTwip(1),
            },
          },
        },
        footers: {
          default: new Footer({
            children: [
              new Paragraph({
                alignment: AlignmentType.CENTER,
                children: [new TextRun({ children: [PageNumber.CURRENT], font: FONT, size: SIZE })],
              }),
            ],
          }),
        },
        children,
      },
    ],
  });
  return Buffer.from(await Packer.toBuffer(doc));
}

// ---------------------------------------------------------------- data

export type CaptionOverrides = {
  clientPosition?: string | null;
  opposingParty?: string | null;
  caseNumber?: string | null;
  county?: string | null;
};

export class ExportError extends Error {
  constructor(public code: string, message: string, public status = 400) {
    super(message);
  }
}

async function requireComponent(slug: string): Promise<string> {
  const body = await componentBodyBySlug(slug);
  if (!body?.trim()) throw new ExportError("component_missing", `DocForge component "${slug}" is missing or empty`, 500);
  return body;
}

/** Extracted text often repeats its own label ("INTERROGATORY NO. 1: ..."); the export prints its own. */
function stripLabel(text: string): string {
  return text.replace(/^\s*(interrogatory|request\s+for\s+production)\s+no\.?\s*\d+[a-z]?\s*[:.]\s*/i, "");
}

type QuestionRow = Pick<
  typeof discoveryQuestions.$inferSelect,
  "id" | "questionNumber" | "questionType" | "originalText" | "clientAnswer" | "isObjectionable" | "objectionText"
> & { clientAnswerFiles?: unknown };

/** An upload-only answer: name the files the client produced. */
function filesText(files: unknown): string | null {
  const names = Array.isArray(files) ? files.map((f) => f?.fileName).filter((n) => typeof n === "string" && n) : [];
  return names.length ? `Documents produced: ${names.join(", ")}.` : null;
}

/**
 * Rows -> export questions. Response: latest firm answer, else the client's;
 * objection when flagged. Supplemental: only questions with supplements, each
 * supplement's firm-reviewed text (else the client's), in order; no objections.
 */
export function toExportQuestions(
  mode: ExportMode,
  rows: QuestionRow[],
  data: {
    firmAnswers: Map<string, string>;
    supplements: Array<{ questionId: string; text: string; firmText: string | null }>;
    privileged: Set<string>;
  },
): ExportQuestion[] {
  if (mode === "supplemental") {
    const byQ = new Map<string, string[]>();
    for (const sp of data.supplements) {
      byQ.set(sp.questionId, [...(byQ.get(sp.questionId) ?? []), sp.firmText?.trim() || answerText(sp.text) || ""]);
    }
    return rows
      .filter((q) => byQ.has(q.id))
      .map((q) => ({
        number: q.questionNumber,
        type: q.questionType,
        text: stripLabel(q.originalText),
        answer: byQ.get(q.id)!.join("\n\n"),
        objection: null,
        privileged: false,
      }));
  }
  return rows.map((q) => ({
    number: q.questionNumber,
    type: q.questionType,
    text: stripLabel(q.originalText),
    answer: data.firmAnswers.get(q.id) ?? answerText(q.clientAnswer) ?? filesText(q.clientAnswerFiles),
    objection: q.isObjectionable && q.objectionText?.trim() ? q.objectionText.trim() : null,
    privileged: data.privileged.has(q.id),
  }));
}

export async function loadExportInput(
  setId: string,
  matterId: string,
  mode: ExportMode,
  overrides: CaptionOverrides = {},
): Promise<{ input: ExportInput; setTitle: string }> {
  const [set] = await db.select().from(discoverySets).where(eq(discoverySets.id, setId));
  if (!set || set.matterId !== matterId) throw new ExportError("not_found", "Discovery set not found", 404);

  const caption = await getCaptionData(matterId, overrides.clientPosition || null);
  if (!caption.clientRole) {
    throw new ExportError(
      "client_position_required",
      "This matter has no client position (Petitioner, Respondent, Plaintiff or Defendant). Choose one to export.",
    );
  }
  if (overrides.opposingParty?.trim()) caption.opposingName = overrides.opposingParty.trim();
  if (overrides.caseNumber?.trim()) caption.caseNumber = overrides.caseNumber.trim();
  if (overrides.county?.trim()) caption.county = overrides.county.trim();

  const rows = (
    await db
      .select()
      .from(discoveryQuestions)
      .where(eq(discoveryQuestions.discoverySetId, setId))
      .orderBy(asc(discoveryQuestions.sortOrder), asc(discoveryQuestions.createdAt))
  ).filter((q) => q.questionType !== "definition" && q.questionType !== "instruction");

  const privilegeLog = await getPrivilegeLog(setId);

  const firm = mode === "response" ? await latestFirmAnswers(pool, rows.map((q) => q.id)) : new Map();
  const supplements =
    mode === "supplemental"
      ? (
          await pool.query(
            `SELECT question_id AS "questionId", text, firm_text AS "firmText"
               FROM discovery_supplements WHERE discovery_set_id = $1 ORDER BY created_at`,
            [setId],
          )
        ).rows
      : [];
  const questions = toExportQuestions(mode, rows, {
    firmAnswers: new Map([...firm].map(([k, v]) => [k, v.text])),
    supplements,
    privileged: new Set(privilegeLog.map((p) => p.questionId)),
  });
  if (mode === "supplemental" && questions.length === 0) {
    throw new ExportError("no_supplements", "This set has no client supplements to export.");
  }

  const [caption_, signature, certificate] = await Promise.all([
    requireComponent("circuit-court-caption"),
    requireComponent("pleading-signature-block"),
    requireComponent("cos-efile-counsel"),
  ]);

  const setTitle = set.documentTitle || set.sourceFilename || "Discovery Requests";
  return {
    setTitle,
    input: {
      mode,
      documentTitle: setTitle,
      caption,
      firm: await getFirmSettings(),
      filingDate: todayInFirmZone(),
      questions,
      privilegeLog,
      components: { caption: caption_, signature, certificate },
    },
  };
}

const slug = (s: string) =>
  s.toLowerCase().replace(/[^a-z0-9]+/g, "-").replace(/^-+|-+$/g, "").slice(0, 60);

/** Build and file the response (or supplemental) DOCX on the matter. */
export async function exportAndFileResponse(opts: {
  setId: string;
  matterId: string;
  mode: ExportMode;
  overrides?: CaptionOverrides;
  staffId?: string | null;
}): Promise<{ documentId: string; fileRef: string; displayName: string }> {
  const { input, setTitle } = await loadExportInput(opts.setId, opts.matterId, opts.mode, opts.overrides);
  const buffer = await buildResponseDocx(input);
  const [m] = await db
    .select({ internalNumber: matters.internalNumber })
    .from(matters)
    .where(eq(matters.id, opts.matterId));
  const displayName = exportDisplayName(opts.mode, input.questions.map((q) => q.type), setTitle);
  const docSlug = slug(displayName.split(" — ")[0]);
  // Naming convention: clientname-matter-docname-date-status.docx (draft = working copy).
  const fileName = `${slug(input.caption.clientName)}-${m?.internalNumber || opts.matterId}-${docSlug}-${input.filingDate}-draft.docx`;
  const filed = await fileGeneratedDocument({
    matterId: opts.matterId,
    buffer,
    fileName,
    mimeType: DOCX_MIME,
    displayName,
    source: "discovery_response",
    description: `${opts.mode === "supplemental" ? "Supplemental discovery answers" : "Discovery response"} for set ${opts.setId}`,
    uploadedByStaffId: opts.staffId ?? null,
  });
  return { ...filed, displayName };
}
