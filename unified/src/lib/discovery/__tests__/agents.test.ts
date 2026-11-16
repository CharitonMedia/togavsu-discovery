import { describe, it, expect, vi } from "vitest";
import { promises as fs } from "fs";
import { join } from "path";
import { tmpdir } from "os";
import type {
  AgentAiCaller,
  AgentContext,
  AgentFileInput,
  TrackSpec,
} from "../agents/shared";
import { filesForTrack, runTrackAgent } from "../agents/shared";
import {
  runAllAgents,
  dispatchPlan,
  ALL_TRACKS,
  ASSET_LIABILITY_SPEC,
  COMMUNICATIONS_SPEC,
  DOCUMENTS_SPEC,
  EVIDENCE_SPEC,
  FINANCIAL_SPEC,
  INCOME_SPEC,
  MEDICAL_SPEC,
} from "../agents";

// Production dispatches every track through runTrackAgent (see runAllAgents),
// so the per-track wrappers these tests used to import existed only for the
// tests. They live here now instead of shipping in the app.
const trackRunner =
  (spec: TrackSpec) =>
  (files: AgentFileInput[], ctx: AgentContext, caller?: AgentAiCaller) =>
    runTrackAgent(spec, filesForTrack(spec, files), ctx, caller);

const runFinancialAgent = trackRunner(FINANCIAL_SPEC);
const runIncomeAgent = trackRunner(INCOME_SPEC);
const runAssetLiabilityAgent = trackRunner(ASSET_LIABILITY_SPEC);
const runCommunicationsAgent = trackRunner(COMMUNICATIONS_SPEC);
const runEvidenceAgent = trackRunner(EVIDENCE_SPEC);
const runMedicalAgent = trackRunner(MEDICAL_SPEC);
const runDocumentsAgent = trackRunner(DOCUMENTS_SPEC);
import {
  buildTier1Extract,
  buildTier1Summary,
  writeTier1Output,
} from "../tier1-output";

function ctxServed(overrides: Partial<AgentContext> = {}): AgentContext {
  return {
    requestText: "Produce all bank statements for the period 2026-01-01 through 2026-03-31.",
    preamble: "Plaintiff requests that Defendant produce...",
    track: "rfp_served",
    matterName: "Smith v. Smith",
    ...overrides,
  };
}

function ctxReceived(overrides: Partial<AgentContext> = {}): AgentContext {
  return { ...ctxServed(overrides), track: "rfp_received" };
}

function input(filename: string, docTypes: AgentFileInput["docTypes"], firstWords = ""): AgentFileInput {
  return {
    filename,
    filePath: `/mnt/storage/clients/0000-TST-0000/Discovery/test/${filename}`,
    sidecarPath: null,
    docTypes,
    firstWords,
    fileType: filename.endsWith(".pdf") ? "application/pdf" : "text/plain",
  };
}

describe("financial agent", () => {
  it("extracts bank statement fields and passes through responsiveness", async () => {
    const caller: AgentAiCaller = vi.fn().mockResolvedValue({
      institution_name: "Chase",
      account_number_last4: "1234",
      account_type: "checking",
      statement_period: { start_date: "2026-03-01", end_date: "2026-03-31" },
      opening_balance: 4200.17,
      closing_balance: 3891.44,
      transactions: [
        { date: "2026-03-05", description: "PAYROLL DD", amount: 2500, direction: "credit" },
      ],
      notable_items: [],
      responsiveness: { assessment: "responsive", notes: "matches requested period" },
      privilege: { flagged: false, basis: null, notes: null },
    });

    const result = await runFinancialAgent(
      [input("chase_march.pdf", ["bank_statement"], "Chase statement")],
      ctxReceived(),
      caller,
    );

    expect(result.track).toBe("financial");
    expect(result.files).toHaveLength(1);
    expect(result.files[0].extraction.institution_name).toBe("Chase");
    expect(result.files[0].responsiveness.assessment).toBe("responsive");
    expect(result.files[0].privilege).toBeNull(); // received track — never privilege
    expect(caller).toHaveBeenCalledOnce();
  });

  it("skips files whose doc_types don't intersect financial", async () => {
    const caller: AgentAiCaller = vi.fn();
    const result = await runFinancialAgent(
      [input("txts.pdf", ["text_messages"])],
      ctxReceived(),
      caller,
    );
    expect(result.files).toHaveLength(0);
    expect(caller).not.toHaveBeenCalled();
  });
});

describe("income agent", () => {
  it("extracts paystub fields", async () => {
    const caller: AgentAiCaller = vi.fn().mockResolvedValue({
      employer_name: "ACME Co",
      gross_income: 3000,
      net_income: 2200,
      responsiveness: { assessment: "responsive", notes: null },
    });
    const result = await runIncomeAgent(
      [input("paystub.pdf", ["paystub"])],
      ctxReceived(),
      caller,
    );
    expect(result.files[0].extraction.employer_name).toBe("ACME Co");
  });
});

describe("asset-liability agent", () => {
  it("extracts mortgage fields", async () => {
    const caller: AgentAiCaller = vi.fn().mockResolvedValue({
      item_category: "liability",
      item_type: "mortgage",
      balance: 184300.22,
      responsiveness: { assessment: "responsive", notes: null },
    });
    const result = await runAssetLiabilityAgent(
      [input("mortgage.pdf", ["loan_document"])],
      ctxReceived(),
      caller,
    );
    expect(result.files[0].extraction.item_type).toBe("mortgage");
  });
});

describe("communications agent", () => {
  it("extracts flags and parties", async () => {
    const caller: AgentAiCaller = vi.fn().mockResolvedValue({
      parties: [{ role: "sender", identifier: "John" }],
      flags: { threats: false, admissions: true, contradictions: false, parenting_references: true, financial_disclosures: true },
      responsiveness: { assessment: "partially_responsive", notes: null },
    });
    const result = await runCommunicationsAgent(
      [input("texts.pdf", ["text_messages"])],
      ctxReceived(),
      caller,
    );
    const flags = result.files[0].extraction.flags as Record<string, boolean>;
    expect(flags.admissions).toBe(true);
    expect(result.files[0].responsiveness.assessment).toBe("partially_responsive");
  });
});

describe("evidence agent", () => {
  it("extracts media metadata and relevance assessment", async () => {
    const caller: AgentAiCaller = vi.fn().mockResolvedValue({
      media_type: "photo",
      content_description: "Kitchen damage photo",
      relevance_assessment: "On point for property-damage request",
      flags: { children_depicted: false, property_depicted: true, parties_depicted: false, date_inconsistencies: false },
      responsiveness: { assessment: "responsive", notes: null },
    });
    const result = await runEvidenceAgent(
      [input("kitchen.jpg", ["photo"])],
      ctxReceived(),
      caller,
    );
    expect(result.files[0].extraction.media_type).toBe("photo");
  });
});

describe("medical agent", () => {
  it("extracts provider, diagnoses, and custody-relevance flag", async () => {
    const caller: AgentAiCaller = vi.fn().mockResolvedValue({
      provider_name: "Kirksville PC",
      diagnoses: ["Generalized anxiety"],
      flags: { custody_relevance: true, fitness_relevance: false, mental_health_noted: true, substance_use_noted: false },
      responsiveness: { assessment: "responsive", notes: null },
    });
    const result = await runMedicalAgent(
      [input("records.pdf", ["medical_record"])],
      ctxReceived(),
      caller,
    );
    const flags = result.files[0].extraction.flags as Record<string, boolean>;
    expect(flags.custody_relevance).toBe(true);
  });
});

describe("documents agent", () => {
  it("catches unknowns and legal documents", async () => {
    const caller: AgentAiCaller = vi.fn().mockResolvedValue({
      document_type: "legal_document",
      description: "Adair County custody order",
      responsiveness: { assessment: "responsive", notes: null },
    });
    const result = await runDocumentsAgent(
      [input("order.pdf", ["legal_document"])],
      ctxReceived(),
      caller,
    );
    expect(result.files[0].extraction.document_type).toBe("legal_document");
  });
});

describe("privilege containment", () => {
  it("never sets privilege on rfp_received (opposing party) tracks — even if model returns one", async () => {
    const caller: AgentAiCaller = vi.fn().mockResolvedValue({
      institution_name: "Chase",
      responsiveness: { assessment: "responsive", notes: null },
      privilege: { flagged: true, basis: "Attorney-Client Communication", notes: "should be ignored" },
    });
    const result = await runFinancialAgent(
      [input("stmt.pdf", ["bank_statement"])],
      ctxReceived(),
      caller,
    );
    expect(result.files[0].privilege).toBeNull();
  });

  it("sets privilege on rfp_served (our client's production) when model flags it", async () => {
    const caller: AgentAiCaller = vi.fn().mockResolvedValue({
      document_type: "legal_document",
      responsiveness: { assessment: "responsive", notes: null },
      privilege: { flagged: true, basis: "Attorney Work Product", notes: "internal memo" },
    });
    const result = await runDocumentsAgent(
      [input("memo.pdf", ["legal_document"])],
      ctxServed(),
      caller,
    );
    expect(result.files[0].privilege).toEqual({
      flagged: true,
      basis: "Attorney Work Product",
      notes: "internal memo",
    });
  });

  it("rejects invalid privilege basis on served tracks (falls back to unflagged)", async () => {
    const caller: AgentAiCaller = vi.fn().mockResolvedValue({
      responsiveness: { assessment: "responsive", notes: null },
      privilege: { flagged: true, basis: "I made this up", notes: "bad basis" },
    });
    const result = await runDocumentsAgent(
      [input("ok.pdf", ["legal_document"])],
      ctxServed(),
      caller,
    );
    expect(result.files[0].privilege?.flagged).toBe(false);
    expect(result.files[0].errors.some((e) => e.includes("invalid privilege basis"))).toBe(true);
  });
});

describe("router", () => {
  it("dispatches files with multiple doc_types to every matching agent", async () => {
    const files: AgentFileInput[] = [
      input("tax_packet.pdf", ["tax_return", "paystub"]),
      input("mixed_letter.pdf", ["correspondence", "legal_document"]),
      input("mortgage.pdf", ["loan_document"]),
      input("random.xyz", ["unknown"]),
    ];

    const plan = dispatchPlan(files);
    expect(plan.income).toEqual(["tax_packet.pdf"]);
    expect(plan.communications).toEqual(["mixed_letter.pdf"]);
    expect(plan["asset-liability"]).toEqual(["mortgage.pdf"]);
    expect(plan.documents).toEqual(["mixed_letter.pdf", "random.xyz"]);
    expect(plan.financial).toEqual([]);
    expect(plan.evidence).toEqual([]);
    expect(plan.medical).toEqual([]);
  });

  it("runAllAgents calls each matched track exactly once per file", async () => {
    const callLog: Array<{ prompt: string }> = [];
    const caller: AgentAiCaller = async (args) => {
      callLog.push({ prompt: args.userPrompt });
      return { responsiveness: { assessment: "non_responsive", notes: "stub" } };
    };

    const files: AgentFileInput[] = [
      input("tax.pdf", ["tax_return", "paystub"]),      // income only (both tags in income set)
      input("letter.pdf", ["correspondence", "legal_document"]), // communications + documents
    ];

    const results = await runAllAgents(files, ctxReceived(), caller);
    const tracks = results.map((r) => r.track).sort();
    expect(tracks).toEqual(["communications", "documents", "income"]);
    // tax.pdf → income (1 call). letter.pdf → communications + documents (2 calls). Total 3.
    expect(callLog).toHaveLength(3);
  });

  it("ALL_TRACKS covers every taxonomy tag exactly once", () => {
    const expected = new Set([
      "bank_statement",
      "credit_card_statement",
      "financial_statement",
      "paystub",
      "tax_return",
      "retirement_plan",
      "loan_document",
      "appraisal",
      "insurance_policy",
      "correspondence",
      "text_messages",
      "social_media",
      "photo",
      "video",
      "audio",
      "medical_record",
      "pharmacy_record",
      "medical_authorization",
      "legal_document",
      "receipt",
      "unknown",
    ]);
    const seen = new Set<string>();
    for (const spec of ALL_TRACKS) {
      for (const t of spec.docTypes) {
        expect(seen.has(t)).toBe(false); // no tag in two tracks
        seen.add(t);
      }
    }
    expect(seen).toEqual(expected);
  });
});

describe("tier1-output", () => {
  it("consolidates responsiveness across agents (most responsive wins)", () => {
    const extract = buildTier1Extract({
      requestId: "RFP-001",
      track: "rfp_received",
      allFilenames: ["letter.pdf"],
      agentResults: [
        {
          track: "communications",
          files: [
            {
              filename: "letter.pdf",
              agent: "communications",
              extraction: {},
              responsiveness: { assessment: "partially_responsive", notes: "comms verdict" },
              privilege: null,
              raw_response: null,
              errors: [],
            },
          ],
        },
        {
          track: "documents",
          files: [
            {
              filename: "letter.pdf",
              agent: "documents",
              extraction: {},
              responsiveness: { assessment: "responsive", notes: "docs verdict" },
              privilege: null,
              raw_response: null,
              errors: [],
            },
          ],
        },
      ],
    });
    expect(extract.files[0].consolidated_responsiveness.assessment).toBe("responsive");
    expect(extract.files[0].consolidated_responsiveness.notes).toBe("docs verdict");
  });

  it("consolidates privilege: first flagged agent wins, identified in flagged_by", () => {
    const extract = buildTier1Extract({
      requestId: "RFP-010",
      track: "rfp_served",
      allFilenames: ["memo.pdf"],
      agentResults: [
        {
          track: "documents",
          files: [
            {
              filename: "memo.pdf",
              agent: "documents",
              extraction: {},
              responsiveness: { assessment: "responsive", notes: null },
              privilege: { flagged: true, basis: "Attorney Work Product", notes: "internal memo" },
              raw_response: null,
              errors: [],
            },
          ],
        },
      ],
    });
    expect(extract.files[0].consolidated_privilege).toEqual({
      flagged: true,
      basis: "Attorney Work Product",
      flagged_by: "documents",
      notes: "internal memo",
    });
  });

  it("includes files that no agent matched with empty agents list", () => {
    const extract = buildTier1Extract({
      requestId: "RFP-002",
      track: "rfp_received",
      allFilenames: ["orphan.pdf"],
      agentResults: [],
    });
    expect(extract.files).toHaveLength(1);
    expect(extract.files[0].agents).toEqual([]);
    expect(extract.files[0].consolidated_responsiveness.assessment).toBe("non_responsive");
  });

  it("buildTier1Summary emits the filename and privilege callout", () => {
    const extract = buildTier1Extract({
      requestId: "RFP-099",
      track: "rfp_served",
      allFilenames: ["memo.pdf"],
      agentResults: [
        {
          track: "documents",
          files: [
            {
              filename: "memo.pdf",
              agent: "documents",
              extraction: {},
              responsiveness: { assessment: "responsive", notes: null },
              privilege: { flagged: true, basis: "Attorney-Client Communication", notes: "atty-client" },
              raw_response: null,
              errors: [],
            },
          ],
        },
      ],
    });
    const md = buildTier1Summary(extract);
    expect(md).toMatch(/# Tier 1 Summary — RFP-099/);
    expect(md).toMatch(/### memo\.pdf/);
    expect(md).toMatch(/\*\*Privilege flag:\*\*/);
    expect(md).toMatch(/Patrick review required/);
  });

  it("writes tier1-extract.json and tier1-summary.md atomically", async () => {
    const dir = await fs.mkdtemp(join(tmpdir(), "tier1-output-test-"));
    try {
      const extract = buildTier1Extract({
        requestId: "RFP-003",
        track: "rfp_received",
        allFilenames: ["stmt.pdf"],
        agentResults: [
          {
            track: "financial",
            files: [
              {
                filename: "stmt.pdf",
                agent: "financial",
                extraction: { institution_name: "Chase" },
                responsiveness: { assessment: "responsive", notes: null },
                privilege: null,
                raw_response: null,
                errors: [],
              },
            ],
          },
        ],
      });
      const summary = buildTier1Summary(extract);
      const { extractPath, summaryPath } = await writeTier1Output({
        requestDir: dir,
        extract,
        summaryMarkdown: summary,
      });
      const ej = JSON.parse(await fs.readFile(extractPath, "utf-8"));
      expect(ej.request_id).toBe("RFP-003");
      const md = await fs.readFile(summaryPath, "utf-8");
      expect(md).toMatch(/### stmt\.pdf/);
    } finally {
      await fs.rm(dir, { recursive: true, force: true });
    }
  });
});
