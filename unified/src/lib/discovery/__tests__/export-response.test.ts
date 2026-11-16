import { describe, it, expect, afterAll, vi } from "vitest";
import JSZip from "jszip";
import { roleFromPosition, opposingRoleOf, courtLineFor, type CaptionData } from "../caption-data";
import { buildResponseDocx, toExportQuestions, filingDateLong, type ExportInput } from "../export-response";
import type { FirmSettings } from "@/lib/firm-settings";

// Stage 5 output. Fictitious data only; the DB block reads (never writes) the
// "TEST, Discovery Sandbox" matter.
// Load DATABASE_URL before the static imports below create the pool.
vi.hoisted(() => {
  const fs = require("node:fs") as typeof import("node:fs");
  const path = require("node:path") as typeof import("node:path");
  const envFile = path.resolve(__dirname, "../../../../.env.local");
  if (!process.env.DATABASE_URL && fs.existsSync(envFile)) {
    const m = fs.readFileSync(envFile, "utf8").match(/^DATABASE_URL=(.*)$/m);
    if (m) process.env.DATABASE_URL = m[1].trim();
  }
});
const hasDb = !!process.env.DATABASE_URL && /_dev\b/.test(process.env.DATABASE_URL);
const TEST_MATTER = "4cc9ad61-0caa-4c82-8610-ddc9ff064a25";

// Copies of the DocForge component bodies (/mnt/storage/templates/components/*/body.html).
const CAPTION = `<div class="caption">
  <p class="court">IN THE {{matter_court_type}} COURT OF {{matter_county}} COUNTY</p>
  <p class="state">STATE OF MISSOURI</p>
  <table class="caption-table"><tbody><tr>
    <td class="party-cell"><div class="party-name">{{client_full_name}}</div><div class="party-role">{{matter_client_position}},</div><div class="vs">v.</div><div class="party-name">{{opposing_party_full_name}}</div><div class="party-role">{{opposing_party_role}}.</div></td>
    <td class="case-cell">Case No. {{matter_case_number}}</td>
  </tr></tbody></table>
</div>`;
const SIGNATURE = `<div class="sig-block"><p>Respectfully Submitted,</p>
  <p class="firm-block">{{firm_name}}<br />{{firm_address_line_1}}<br />{{firm_address_line_2}}<br />{{firm_city}}, {{firm_state}} {{firm_zip}}<br />{{firm_phone}} - ph<br />{{firm_fax}} - fax<br />{{firm_email}}</p>
  <p class="attorney-for">Attorney for {{attorney_for_role}}</p>
  <p class="signature-line">By: /s/ {{attorney_name}}</p>
  <p class="attorney-name">{{attorney_name}}, MO Bar No. {{attorney_bar_number}}</p></div>`;
const COS = `<div class="certificate-of-service"><p class="cos-title">Certificate of Service</p>
  <p>I hereby certify that on this {{filing_date_long}}, an electronic copy of the foregoing was sent through the Missouri e-Filing system to counsel of record.</p>
  <p class="signature-line">/s/ {{attorney_name}}</p></div>`;

const firm = {
  firmName: "Example Law Office LLC",
  attorneyName: "Alex Example",
  barNumberMo: "99999",
  addressLine1: "1 Test Plaza",
  addressLine2: "",
  city: "Testville",
  stateCode: "MO",
  zip: "60000",
  phone: "(555) 010-0000",
  fax: "",
  email: "office@example.test",
} as FirmSettings;

const caption: CaptionData = {
  courtLine: courtLineFor("circuit", "Adair"),
  county: "Adair",
  caseNumber: "26AR-CV00001",
  clientName: "Pat Sample",
  clientRole: "Plaintiff",
  opposingName: "Jordan Fixture",
  opposingRole: "Defendant",
  opposingCounsel: null,
  firm: { name: firm.firmName, attorney: firm.attorneyName, barNumber: "99999", address: "", phone: firm.phone, fax: null, email: firm.email },
};

const rows = [
  { id: "q1", questionNumber: "1", questionType: "interrogatory", originalText: "INTERROGATORY NO. 1: State your full name.", clientAnswer: "client says Pat", isObjectionable: false, objectionText: null },
  { id: "q2", questionNumber: "2", questionType: "interrogatory", originalText: "Identify every employer.", clientAnswer: "client employer text", isObjectionable: true, objectionText: "Plaintiff objects to this interrogatory as overbroad." },
  { id: "q3", questionNumber: "1", questionType: "rfp", originalText: "Produce all emails with counsel.", clientAnswer: '["first list entry","second list entry"]', isObjectionable: false, objectionText: null },
];

function input(over: Partial<ExportInput> = {}): ExportInput {
  return {
    mode: "response",
    documentTitle: "Defendant's First Interrogatories to Plaintiff",
    caption,
    firm,
    filingDate: "2026-10-29",
    questions: toExportQuestions("response", rows, {
      firmAnswers: new Map([["q1", "FIRM VERSION: Pat Q. Sample"]]),
      supplements: [],
      privileged: new Set(["q3"]),
    }),
    privilegeLog: [
      {
        id: "p1", questionId: "q3", questionNumber: "1", questionType: "rfp", privType: "attorney_client",
        basis: "Communication seeking legal advice", withheldDate: "2026-01-02", author: "Pat Sample",
        recipients: "Alex Example", description: "Email requesting advice about the lease", createdBy: "x", createdAt: new Date(),
      },
    ],
    components: { caption: CAPTION, signature: SIGNATURE, certificate: COS },
    ...over,
  };
}

async function documentXml(buf: Buffer): Promise<string> {
  const zip = await JSZip.loadAsync(buf);
  const xml = await zip.file("word/document.xml")!.async("string");
  return xml.replace(/<[^>]+>/g, " ").replace(/&quot;/g, "\"").replace(/&apos;/g, "'").replace(/&amp;/g, "&").replace(/\s+/g, " "); // text only
}

describe("caption role mapping", () => {
  it("maps client_position to the caption label and its counterpart", () => {
    expect(roleFromPosition("petitioner")).toBe("Petitioner");
    expect(opposingRoleOf(roleFromPosition("petitioner"))).toBe("Respondent");
    expect(opposingRoleOf(roleFromPosition("respondent"))).toBe("Petitioner");
    expect(opposingRoleOf(roleFromPosition("plaintiff"))).toBe("Defendant");
    expect(opposingRoleOf(roleFromPosition("defendant"))).toBe("Plaintiff");
    expect(roleFromPosition(null)).toBeNull();
    expect(opposingRoleOf(null)).toBeNull();
  });
  it("builds the court line", () => {
    expect(courtLineFor("circuit", "Adair")).toBe("IN THE CIRCUIT COURT OF ADAIR COUNTY, MISSOURI");
    expect(courtLineFor("associate", "Macon")).toBe("IN THE ASSOCIATE CIRCUIT COURT OF MACON COUNTY, MISSOURI");
  });
  it("formats the filing date", () => {
    expect(filingDateLong("2026-10-29")).toBe("29th day of October, 2026");
    expect(filingDateLong("2026-05-01")).toBe("1st day of May, 2026");
    expect(filingDateLong("2026-05-12")).toBe("12th day of May, 2026");
  });
});

describe.skipIf(!hasDb)("getCaptionData (dev DB, read-only)", () => {
  afterAll(async () => {
    const { pool } = await import("@/lib/db");
    await pool.end();
  });
  it("reads the role from the matter, an override wins, firm comes from settings", async () => {
    const { getCaptionData } = await import("../caption-data");
    const { getFirmSettings } = await import("@/lib/firm-settings");
    const { pool } = await import("@/lib/db");
    const pos = (await pool.query(`SELECT client_position FROM matters WHERE id = $1`, [TEST_MATTER])).rows[0]?.client_position;
    const c = await getCaptionData(TEST_MATTER);
    expect(c.clientRole).toBe(roleFromPosition(pos));
    expect(c.opposingRole).toBe(opposingRoleOf(roleFromPosition(pos)));
    const o = await getCaptionData(TEST_MATTER, "petitioner");
    expect([o.clientRole, o.opposingRole]).toEqual(["Petitioner", "Respondent"]);
    const f = await getFirmSettings();
    expect(c.firm.name).toBe(f.firmName);
    expect(c.firm.attorney).toBe(f.attorneyName);
  });
});

describe("buildResponseDocx", () => {
  it("uses the matter's party label, firm answers, objections, components and the privilege exhibit", async () => {
    const text = await documentXml(await buildResponseDocx(input()));
    expect(text).toContain("Plaintiff Pat Sample");
    expect(text).toContain("Attorney for Plaintiff");
    expect(text).toContain("Subject to and without waiving the foregoing objection, Plaintiff states:");
    expect(text).not.toMatch(/Respondent|Petitioner|Salisbury/);
    expect(text).toContain("FIRM VERSION: Pat Q. Sample"); // firm answer wins
    expect(text).not.toContain("client says Pat");
    expect(text).toContain("client employer text"); // client fallback
    expect(text).toContain("Plaintiff objects to this interrogatory as overbroad.");
    expect(text).toContain("IN THE CIRCUIT COURT OF ADAIR COUNTY");
    expect(text).toContain("Case No. 26AR-CV00001");
    expect(text).toContain("1 Test Plaza");
    expect(text).not.toContain("- fax"); // empty firm fax line dropped
    expect(text).toContain("29th day of October, 2026");
    expect(text).toContain("Exhibit A: Privilege Log");
    expect(text).toContain("Email requesting advice about the lease");
    expect(text).toContain("see Exhibit A, Privilege Log");
    expect(text).not.toContain("INTERROGATORY NO. 1: INTERROGATORY"); // label printed once
    expect(text).toContain("first list entry");
    expect(text).not.toContain('["first');
  });

  it("is US Letter, not the docx default A4", async () => {
    const zip = await JSZip.loadAsync(await buildResponseDocx(input()));
    const xml = await zip.file("word/document.xml")!.async("string");
    expect(xml).toMatch(/<w:pgSz w:w="12240" w:h="15840"/);
  });

  it("omits the exhibit when there are no claims", async () => {
    const text = await documentXml(await buildResponseDocx(input({ privilegeLog: [] })));
    expect(text).not.toContain("Exhibit A");
  });

  it("refuses to build without a client role", async () => {
    await expect(buildResponseDocx(input({ caption: { ...caption, clientRole: null } }))).rejects.toThrow(
      "client_position_required",
    );
  });

  it("supplemental mode includes only supplemented questions, firm text first", async () => {
    const qs = toExportQuestions("supplemental", rows, {
      firmAnswers: new Map(),
      supplements: [
        { questionId: "q2", text: "client supplement raw", firmText: "FIRM REVIEWED SUPPLEMENT" },
        { questionId: "q2", text: "second client supplement", firmText: null },
      ],
      privileged: new Set(),
    });
    expect(qs.map((q) => q.number)).toEqual(["2"]);
    const text = await documentXml(await buildResponseDocx(input({ mode: "supplemental", questions: qs })));
    expect(text).toContain("SUPPLEMENTAL ANSWERS TO");
    expect(text).toContain("FIRM REVIEWED SUPPLEMENT");
    expect(text).toContain("second client supplement");
    expect(text).not.toContain("client supplement raw");
    expect(text).not.toContain("State your full name.");
    expect(text).not.toContain("Exhibit A");
    expect(text).toContain("Certificate of Service".toUpperCase());
  });

  it("an upload-only answer names the files, not [NO ANSWER PROVIDED]", async () => {
    const upload = { ...rows[2], id: "q4", clientAnswer: null, clientAnswerFiles: [{ fileName: "a.pdf" }, { fileName: "b.pdf" }] };
    const qs = toExportQuestions("response", [upload], { firmAnswers: new Map(), supplements: [], privileged: new Set() });
    expect(qs[0].answer).toBe("Documents produced: a.pdf, b.pdf.");
    const text = await documentXml(await buildResponseDocx(input({ questions: qs, privilegeLog: [] })));
    expect(text).toContain("Documents produced: a.pdf, b.pdf.");
    expect(text).not.toContain("[NO ANSWER PROVIDED]");
  });
});
