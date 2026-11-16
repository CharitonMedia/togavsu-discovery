/**
 * Stage 6 (answers received): pass parsers, pass isolation, candor never in an
 * outgoing document, one motion section per objected question, people CSV.
 * Fictitious data only.
 */
import { describe, expect, it, vi, beforeEach } from "vitest";
import { execFileSync } from "child_process";
import { join } from "node:path";
import mammoth from "mammoth";

const h = vi.hoisted(() => {
  const saved: Array<Record<string, unknown>> = [];
  // Drizzle-shaped stub: every builder call chains; awaiting yields [].
  const chain = (): unknown =>
    new Proxy(function () {}, {
      get(_t, prop) {
        if (prop === "then") return (resolve: (v: unknown) => void) => resolve([]);
        return (...args: unknown[]) => {
          if (prop === "set") saved.push(args[0] as Record<string, unknown>);
          return chain();
        };
      },
    });
  return { saved, chain };
});

vi.mock("@/lib/db", () => ({
  db: { update: h.chain, select: h.chain, delete: h.chain, insert: h.chain },
  pool: { query: vi.fn(async () => ({ rows: [] })) },
}));
vi.mock("../model-provider", () => ({ callModelJson: vi.fn() }));
vi.mock("../extract-metadata", () => ({ extractMetadata: vi.fn(async () => ({})) }));
vi.mock("../analysis-pdf", async (orig) => ({
  ...(await orig<typeof import("../analysis-pdf")>()),
  saveAnalysisPdfDocument: vi.fn(async () => "report-doc-1"),
}));

import { callModelJson } from "../model-provider";
import {
  mergePeople,
  parseCandor,
  parseConsistency,
  parseInventory,
  parsePeople,
  parseSufficiency,
  processAnalysis,
  runPass,
  splitQuestionsAndAnswers,
} from "../process-analysis";
import { csvCell, guardInventory, letterItems, motionSections, peopleCsv, type OpposingAnalysis } from "../opposing-analysis";
import { letterPayload } from "../opposing-outputs";
import { generateMotionToCompel } from "../generate-motion";
import type { CaptionData } from "../caption-data";

const DOC = `INTERROGATORY NO. 1: State your current address.
ANSWER: 12 Sample Rd, Exampleville, MO 63501.

INTERROGATORY NO. 2: Identify each bank account you held since 2020.
ANSWER: Objection, overly broad. Without waiving, one checking account.

INTERROGATORY NO. 3: Identify every witness.
ANSWER:
`;

const SENTINEL = "SLIPPERY-SENTINEL-7731";

const ANALYSIS: OpposingAnalysis = {
  split: {
    status: "done",
    items: [
      { number: "1", question: "State your current address.", answer: "12 Sample Rd." },
      { number: "2", question: "Identify each bank account.", answer: "Objection, overly broad. One checking account." },
      { number: "3", question: "Identify every witness.", answer: "" },
      { number: "4", question: "State your income.", answer: "Enough." },
    ],
  },
  inventory: {
    status: "done",
    items: [
      { question_number: "1", state: "answered", objection: null, answer_summary: "Address given" },
      { question_number: "2", state: "objected", objection: { grounds: "overly broad", text: "Objection, overly broad." }, answer_summary: "" },
      { question_number: "3", state: "blank", objection: null, answer_summary: "" },
      { question_number: "4", state: "answered", objection: null, answer_summary: "Vague" },
    ],
  },
  sufficiency: {
    status: "done",
    items: [
      { question_number: "1", meets_call: true, completeness: "complete", missing: "", why: "" },
      { question_number: "4", meets_call: false, completeness: "partial", missing: "Gross monthly income amount", why: "No figure given." },
    ],
  },
  candor: { status: "done", items: [{ question_number: "4", quote: "Enough.", reason: SENTINEL }] },
};

const CAPTION: CaptionData = {
  courtLine: "IN THE CIRCUIT COURT OF EXAMPLE COUNTY, MISSOURI",
  county: "Example",
  caseNumber: "26EX-DR00001",
  clientName: "Pat Sandbox",
  clientRole: "Petitioner",
  opposingName: "Roe Sandbox",
  opposingRole: "Respondent",
  opposingCounsel: null,
  firm: { name: "Example Firm, LLC", attorney: "A. Lawyer", barNumber: "00000", address: "1 Main St\nTown, MO 00000", phone: "(555) 555-0100", fax: null, email: "a@example.test" },
};

describe("pass parsers", () => {
  it("inventory: reads items, infers state from an objection, rejects a missing list", () => {
    expect(parseInventory({ items: [{ question_number: 2, objection: { grounds: "g", text: "t" } }] })[0]).toMatchObject({
      question_number: "2",
      state: "objected",
      objection: { grounds: "g", text: "t" },
    });
    expect(() => parseInventory({ nope: [] })).toThrow(/items/);
  });
  it("people: drops nameless rows and normalizes contact", () => {
    const p = parsePeople({ people: [{ name: "Jane Example", contact: { phone: "555" } }, { name: "" }] });
    expect(p).toHaveLength(1);
    expect(p[0].contact).toEqual({ address: null, phone: "555", email: null });
    expect(() => parsePeople("garbage")).toThrow();
  });
  it("sufficiency: meets_call only when literally true; bad completeness falls back", () => {
    const s = parseSufficiency({ items: [{ question_number: "1", meets_call: "yes", completeness: "meh", missing: "dates" }] });
    expect(s[0]).toMatchObject({ meets_call: false, completeness: "partial", missing: "dates" });
  });
  it("consistency: keeps only conflicts with both quotes", () => {
    const c = parseConsistency({ conflicts: [{ kind: "date", a: { question_number: "1", quote: "x" }, b: { question_number: "2", quote: "y" } }, { a: { quote: "x" } }] });
    expect(c).toHaveLength(1);
  });
  it("candor: needs a question number and a reason", () => {
    expect(parseCandor({ items: [{ question_number: "1", reason: "r" }, { reason: "r" }] })).toHaveLength(1);
  });
  it("runPass never throws", async () => {
    const r = await runPass("x", async () => {
      throw new Error("boom");
    });
    expect(r).toMatchObject({ status: "failed", error: "boom" });
  });
});

describe("split", () => {
  it("separates each question from its answer", () => {
    const items = splitQuestionsAndAnswers(DOC);
    expect(items.map((i) => i.number)).toEqual(["1", "2", "3"]);
    expect(items[0].answer).toBe("12 Sample Rd, Exampleville, MO 63501.");
    expect(items[0].question).toContain("State your current address.");
    expect(items[2].answer).toBe("");
  });

  // Fixture text: docs/model-comparison/fixtures (fictitious, Stage 7).
  const fixture = async (n: string) =>
    (await mammoth.extractRawText({ path: join(__dirname, "../../../../docs/model-comparison/fixtures", n) })).value;

  it("answers-2: skips General Objections, keeps RFP and ROG numbering apart (12 items)", async () => {
    const items = splitQuestionsAndAnswers(await fixture("answers-2.docx"));
    expect(items.map((i) => i.number)).toEqual([
      ...[1, 2, 3, 4, 5, 6, 7, 8].map((n) => `Request for Production ${n}`),
      ...[1, 2, 3, 4].map((n) => `Interrogatory ${n}`),
    ]);
    expect(items[0].question).toMatch(/^REQUEST FOR PRODUCTION NO\. 1:/);
    expect(items[8].question).toMatch(/^INTERROGATORY NO\. 1:/);
    expect(items[7].answer).not.toContain("ANSWERS TO INTERROGATORIES");
  });

  it("last answer stops at the signature block (answers-1 Q10 is blank)", async () => {
    const items = splitQuestionsAndAnswers(await fixture("answers-1.docx"));
    expect(items).toHaveLength(10);
    expect(items[9]).toMatchObject({ number: "10", answer: "" });
    expect(items[9].question).not.toMatch(/Respectfully|VERIFICATION|CERTIFICATE/);
  });
});

describe("processAnalysis", () => {
  beforeEach(() => {
    h.saved.length = 0;
    vi.spyOn(console, "warn").mockImplementation(() => {});
    vi.spyOn(console, "log").mockImplementation(() => {});
  });

  it("one failed pass does not block the others", async () => {
    const out: Record<string, unknown> = {
      "discovery.people": { people: [{ name: "Jane Example", question_number: "3" }] },
      "discovery.sufficiency": { items: [{ question_number: "1", meets_call: true }] },
      "discovery.consistency": { conflicts: [] },
      "discovery.candor": { items: [] },
    };
    vi.mocked(callModelJson).mockImplementation(async (opts, parse) => {
      if (opts.purpose === "discovery.inventory") throw new Error("openai HTTP 500");
      return parse(out[opts.purpose!]);
    });
    const r = await processAnalysis({ discoverySetId: "set-1", parsedText: DOC, definitions: null, instructions: null });
    const final = h.saved.at(-1)!.analysis as OpposingAnalysis;
    expect(final.inventory).toMatchObject({ status: "failed", error: "openai HTTP 500" });
    for (const p of ["split", "people", "sufficiency", "consistency", "candor", "report"] as const) {
      expect(final[p]?.status, p).toBe("done");
    }
    expect(h.saved.at(-1)!.status).toBe("ready");
    expect(r.reportDocumentId).toBe("report-doc-1");
    // saved after every pass, not only at the end
    expect(h.saved.filter((s) => s.analysis).length).toBeGreaterThanOrEqual(8);
    const purposes = vi.mocked(callModelJson).mock.calls.map((c) => c[0].purpose);
    expect(new Set(purposes)).toEqual(
      new Set(["discovery.inventory", "discovery.people", "discovery.sufficiency", "discovery.consistency", "discovery.candor"]),
    );
    expect(vi.mocked(callModelJson).mock.calls.every((c) => (c[0].timeoutMs ?? 0) >= 120_000)).toBe(true);
  });

  it("blank answers reach sufficiency", async () => {
    vi.mocked(callModelJson).mockReset();
    vi.mocked(callModelJson).mockImplementation(async (_opts, parse) =>
      parse({ items: [], people: [], conflicts: [] }),
    );
    await processAnalysis({ discoverySetId: "set-1", parsedText: DOC, definitions: null, instructions: null });
    const call = vi.mocked(callModelJson).mock.calls.find((c) => c[0].purpose === "discovery.sufficiency")!;
    expect(call[0].userPrompt).toContain('<item number="3">'); // item 3's answer is blank
  });
});

describe("outgoing documents", () => {
  it("candor never appears in motion or letter inputs", () => {
    expect(JSON.stringify(motionSections(ANALYSIS))).not.toContain(SENTINEL);
    expect(JSON.stringify(letterItems(ANALYSIS))).not.toContain(SENTINEL);
    expect(JSON.stringify(letterPayload(CAPTION, "interrogatories", ANALYSIS))).not.toContain(SENTINEL);
  });

  it("motion: one section per objected question with question, answer and objection", () => {
    const m = motionSections(ANALYSIS);
    expect(m.objections).toEqual([
      {
        question_number: "2",
        grounds: "overly broad",
        text: "Objection, overly broad.",
        question_text: "Identify each bank account.",
        answer_text: "Objection, overly broad. One checking account.",
      },
    ]);
    expect(m.deficiencies.map((d) => d.question_number)).toEqual(["3", "4"]);
  });

  it("letter: unanswered and incomplete answers; placeholder when no counsel on file", () => {
    const p = letterPayload(CAPTION, "interrogatories", ANALYSIS);
    expect(p.items.map((i) => i.label)).toEqual(["Interrogatory No. 3", "Interrogatory No. 4"]);
    expect(p.items[0].problem).toBe("Not answered.");
    expect(p.fields.recipient).toMatch(/add before sending/);
    expect(p.fields.re_line).toBe("Pat Sandbox v. Roe Sandbox");
  });

  it("an item the model called blank but whose split answer has text is never 'not answered'", () => {
    const a: OpposingAnalysis = {
      split: { status: "done", items: [
        { number: "Request for Production 2", question: "Produce statements.", answer: "Respondent will produce statements." },
        { number: "Request for Production 7", question: "Produce titles.", answer: "  " },
      ] },
      inventory: { status: "done", items: [
        { question_number: "Request for Production 2", state: "blank", objection: null, answer_summary: "" },
        { question_number: "Request for Production 7", state: "blank", objection: null, answer_summary: "" },
      ] },
    };
    expect(guardInventory(a.inventory!.items!, a.split!.items).map((i) => i.state)).toEqual(["answered", "blank"]);
    expect(motionSections(a).deficiencies.map((d) => d.question_number)).toEqual(["Request for Production 7"]);
    expect(letterItems(a).map((i) => i.question_number)).toEqual(["Request for Production 7"]);
    // a label that names its type prints as-is; bare numbers keep the prefix (see the letter test above)
    expect(letterPayload(CAPTION, null, a).items.map((i) => i.label)).toEqual(["Request for Production 7"]);
  });

  it("motion DOCX has one section per objected question", async () => {
    const objections = [1, 2, 3].map((n) => ({
      question_number: String(n),
      grounds: "vague",
      text: `Objection text ${n}`,
      question_text: `Question text ${n}`,
      answer_text: `Answer text ${n}`,
    }));
    const { buffer } = await generateMotionToCompel({
      county: "Example",
      caseNumber: "26EX-DR00001",
      clientName: "Pat Sandbox",
      clientRole: "Petitioner",
      opposingName: "Roe Sandbox",
      opposingRole: "Respondent",
      clientOnTop: true,
      firm: CAPTION.firm,
      documentTitle: "First Interrogatories",
      discoveryType: "interrogatories",
      deficiencies: [],
      objections,
    });
    const text = execFileSync("python3", ["-c", "import sys,io;from docx import Document;print('\\n'.join(p.text for p in Document(io.BytesIO(sys.stdin.buffer.read())).paragraphs))"], {
      input: buffer,
    }).toString();
    for (const n of [1, 2, 3]) {
      expect(text.split(`Question: Question text ${n}`).length - 1).toBe(1);
      expect(text).toContain(`Answer: Answer text ${n}`);
      expect(text).toContain(`"Objection text ${n}"`);
    }
    expect(text).toContain("A. Lawyer, Example Firm, LLC");
    expect(text).not.toContain("105 S. Elson");
  });
});

describe("people CSV", () => {
  it("escapes commas, quotes, newlines and formula starters", () => {
    expect(csvCell("a,b")).toBe('"a,b"');
    expect(csvCell('say "hi"')).toBe('"say ""hi"""');
    expect(csvCell("line1\nline2")).toBe('"line1\nline2"');
    expect(csvCell("=HYPERLINK(1)")).toBe("'=HYPERLINK(1)");
    expect(csvCell(null)).toBe("");
    const csv = peopleCsv([
      {
        entityName: "Doe, Jane",
        role: "sister",
        context: 'called "JJ"',
        firstMentionedIn: "4",
        contactInfo: { address: { line1: "12 Sample Rd", city: "Town", state: "MO", zip: "00000" }, phone: "555", email: null },
        flags: { quote: "my sister" },
        contactId: null,
      },
    ]);
    const [header, row] = csv.trim().split("\r\n");
    expect(header.split(",")).toHaveLength(9);
    expect(row).toBe('"Doe, Jane",sister,"called ""JJ""",4,my sister,"12 Sample Rd, Town, MO 00000",555,,no');
  });

  it("merges the same person named twice", () => {
    const base = { quote: "", who: "", relationship: "", contact: { address: null, phone: null, email: null } };
    const m = mergePeople([
      { ...base, name: "Jane Example", question_number: "1", mentions: [] },
      { ...base, name: "jane  example", question_number: "5", mentions: [], contact: { address: null, phone: "555", email: null } },
    ]);
    expect(m).toHaveLength(1);
    expect(m[0].mentions).toEqual(["1", "5"]);
    expect(m[0].contact.phone).toBe("555");
  });
});

describe("stripNumberHeading", () => {
  it("drops the question's own number heading, keeps plain text", async () => {
    const { stripNumberHeading } = await import("../opposing-analysis");
    expect(stripNumberHeading("REQUEST FOR PRODUCTION NO. 2: All pay stubs.")).toBe("All pay stubs.");
    expect(stripNumberHeading("INTERROGATORY NO. 1: State your address.")).toBe("State your address.");
    expect(stripNumberHeading("State your address.")).toBe("State your address.");
  });
});
