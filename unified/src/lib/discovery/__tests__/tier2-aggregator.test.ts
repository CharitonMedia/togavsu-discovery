import { describe, it, expect } from "vitest";
import { runAggregation } from "../tier2-aggregator";
import type { Tier1Extract } from "../tier1-output";

const MATTER = {
  matter_id: "00000000-0000-0000-0000-000000000001",
  client_name: "Smith, John",
  case_name: "Smith, John - Family Law - 2026",
};

function fileWith(agentName: string, extraction: Record<string, unknown>, overrides: Partial<{
  filename: string;
  responsiveness: "responsive" | "partially_responsive" | "non_responsive" | "scope_flag";
}> = {}): Tier1Extract["files"][number] {
  return {
    filename: overrides.filename ?? "doc.pdf",
    agents: [
      {
        agent: agentName,
        extraction,
        responsiveness: { assessment: overrides.responsiveness ?? "responsive", notes: null },
        privilege: null,
        errors: [],
      },
    ],
    consolidated_responsiveness: { assessment: overrides.responsiveness ?? "responsive", notes: null },
    consolidated_privilege: { flagged: false, basis: null, flagged_by: null, notes: null },
  };
}

function extractFor(requestId: string, files: Tier1Extract["files"]): Tier1Extract {
  return {
    generated_at: "2026-04-20T12:00:00.000Z",
    request_id: requestId,
    track: "rfp_received",
    files,
    agent_runs: [],
  };
}

describe("runAggregation — financial consolidation", () => {
  it("groups statement periods for the same account across requests", () => {
    const ext1 = extractFor("RFP-001", [
      fileWith("financial", {
        institution_name: "Chase",
        account_number_last4: "1234",
        account_type: "checking",
        statement_period: { start_date: "2026-01-01", end_date: "2026-01-31" },
        opening_balance: 1000,
        closing_balance: 1200,
      }, { filename: "jan.pdf" }),
    ]);
    const ext2 = extractFor("RFP-002", [
      fileWith("financial", {
        institution_name: "Chase",
        account_number_last4: "1234",
        account_type: "checking",
        statement_period: { start_date: "2026-02-01", end_date: "2026-02-28" },
        opening_balance: 1200,
        closing_balance: 1800,
      }, { filename: "feb.pdf" }),
    ]);

    const result = runAggregation({
      matter: MATTER,
      tier1Extracts: [ext1, ext2],
      nowIso: () => "2026-04-20T12:00:00.000Z",
    });

    expect(result.financialPicture.accounts).toHaveLength(1);
    const acct = result.financialPicture.accounts[0];
    expect(acct.institution_name).toBe("Chase");
    expect(acct.account_number_last4).toBe("1234");
    expect(acct.statement_periods).toHaveLength(2);
    expect(acct.latest_known_balance).toBe(1800);
    expect(acct.latest_balance_date).toBe("2026-02-28");
    expect(result.financialPicture.gaps.filter((g) => g.kind === "statement_period_gap")).toHaveLength(0);
  });

  it("consolidates income periods under a single employer", () => {
    const ext = extractFor("RFP-003", [
      fileWith("income", {
        employer_name: "ACME Co",
        pay_period: { start_date: "2026-03-01", end_date: "2026-03-15" },
        gross_income: 3000,
        net_income: 2200,
        year_to_date: { gross: 12000, net: 8800 },
      }, { filename: "paystub1.pdf" }),
      fileWith("income", {
        employer_name: "ACME Co",
        pay_period: { start_date: "2026-03-16", end_date: "2026-03-31" },
        gross_income: 3000,
        net_income: 2200,
        year_to_date: { gross: 15000, net: 11000 },
      }, { filename: "paystub2.pdf" }),
    ]);
    const result = runAggregation({ matter: MATTER, tier1Extracts: [ext] });
    expect(result.financialPicture.income_sources).toHaveLength(1);
    const src = result.financialPicture.income_sources[0];
    expect(src.employer_name).toBe("ACME Co");
    expect(src.periods).toHaveLength(2);
    expect(src.periods[0].start_date).toBe("2026-03-01");
    expect(src.periods[1].start_date).toBe("2026-03-16");
  });

  it("splits asset-liability items into the correct buckets", () => {
    const ext = extractFor("RFP-004", [
      fileWith("asset-liability", {
        item_category: "liability",
        item_type: "mortgage",
        description: "123 Main St",
        balance: 184300,
        institution: "Truman Bank",
        key_dates: { origination: "2022-07-14", maturity: "2052-07-14" },
      }, { filename: "mortgage.pdf" }),
      fileWith("asset-liability", {
        item_category: "asset",
        item_type: "appraisal",
        description: "123 Main St appraised value",
        current_value: 285000,
        key_dates: { valuation: "2026-01-10" },
      }, { filename: "appraisal.pdf" }),
      fileWith("asset-liability", {
        item_category: "insurance",
        item_type: "term life",
        description: "$500k term policy",
        institution: "State Farm",
        key_dates: { policy_start: "2024-01-01", policy_end: "2044-01-01" },
      }, { filename: "policy.pdf" }),
    ]);
    const result = runAggregation({ matter: MATTER, tier1Extracts: [ext] });
    expect(result.financialPicture.assets).toHaveLength(1);
    expect(result.financialPicture.liabilities).toHaveLength(1);
    expect(result.financialPicture.insurance).toHaveLength(1);
    expect(result.financialPicture.liabilities[0].balance).toBe(184300);
    expect(result.financialPicture.assets[0].current_value).toBe(285000);
  });
});

describe("runAggregation — gap detection", () => {
  it("flags a missing month between two statements for the same account", () => {
    const ext1 = extractFor("RFP-001", [
      fileWith("financial", {
        institution_name: "Chase",
        account_number_last4: "1234",
        account_type: "checking",
        statement_period: { start_date: "2026-01-01", end_date: "2026-01-31" },
        opening_balance: 1000,
        closing_balance: 1200,
      }, { filename: "jan.pdf" }),
    ]);
    const ext2 = extractFor("RFP-002", [
      fileWith("financial", {
        institution_name: "Chase",
        account_number_last4: "1234",
        account_type: "checking",
        // March statement — February is missing
        statement_period: { start_date: "2026-03-01", end_date: "2026-03-31" },
        opening_balance: 1800,
        closing_balance: 2100,
      }, { filename: "mar.pdf" }),
    ]);
    const result = runAggregation({ matter: MATTER, tier1Extracts: [ext1, ext2] });
    const periodGaps = result.financialPicture.gaps.filter((g) => g.kind === "statement_period_gap");
    expect(periodGaps).toHaveLength(1);
    expect(periodGaps[0].description).toMatch(/2026-01-31/);
    expect(periodGaps[0].description).toMatch(/2026-03-01/);
  });

  it("flags referenced-but-not-produced account from a notable_items mention", () => {
    const ext = extractFor("RFP-001", [
      fileWith("financial", {
        institution_name: "Chase",
        account_number_last4: "1234",
        account_type: "checking",
        statement_period: { start_date: "2026-01-01", end_date: "2026-01-31" },
        notable_items: ["$10000 transfer to account ending 9876 on 01-15"],
      }, { filename: "jan.pdf" }),
    ]);
    const result = runAggregation({ matter: MATTER, tier1Extracts: [ext] });
    const refGaps = result.financialPicture.gaps.filter(
      (g) => g.kind === "referenced_account_not_produced",
    );
    expect(refGaps).toHaveLength(1);
    expect(refGaps[0].description).toMatch(/9876/);
  });

  it("does NOT flag 4-digit years or dollar amounts as unproduced accounts (QC Finding #1)", () => {
    // Notable items with bare 4-digit numbers (not preceded by "account" or
    // a masking prefix) must not generate false-positive gaps.
    const ext = extractFor("RFP-001", [
      fileWith("financial", {
        institution_name: "Chase",
        account_number_last4: "1234",
        account_type: "checking",
        statement_period: { start_date: "2026-01-01", end_date: "2026-01-31" },
        notable_items: [
          "Balance reported in 2024 dollars",
          "$1500.00 transfer dated 2026-01-15",
          "Cashback credit of 0500 reward points",
        ],
      }, { filename: "stmt.pdf" }),
    ]);
    const result = runAggregation({ matter: MATTER, tier1Extracts: [ext] });
    const refGaps = result.financialPicture.gaps.filter(
      (g) => g.kind === "referenced_account_not_produced",
    );
    expect(refGaps).toHaveLength(0);
  });

  it("still flags masked-prefix account references like ****9876", () => {
    const ext = extractFor("RFP-001", [
      fileWith("financial", {
        institution_name: "Chase",
        account_number_last4: "1234",
        notable_items: ["Wire to ****9876 on 01-12", "Transfer to account #5555 on 01-20"],
      }, { filename: "stmt.pdf" }),
    ]);
    const result = runAggregation({ matter: MATTER, tier1Extracts: [ext] });
    const refGaps = result.financialPicture.gaps.filter(
      (g) => g.kind === "referenced_account_not_produced",
    );
    expect(refGaps.map((g) => g.description).sort()).toEqual([
      expect.stringMatching(/5555/),
      expect.stringMatching(/9876/),
    ]);
  });

  it("flags requests with no responsive documents", () => {
    const empty = extractFor("RFP-007", []);
    const allNonResponsive = extractFor("RFP-008", [
      fileWith("documents", { document_type: "receipt" }, { responsiveness: "non_responsive" }),
    ]);
    const result = runAggregation({ matter: MATTER, tier1Extracts: [empty, allNonResponsive] });
    const gaps = result.financialPicture.gaps.filter(
      (g) => g.kind === "request_with_no_responsive_docs",
    );
    expect(gaps.map((g) => g.request_id).sort()).toEqual(["RFP-007", "RFP-008"]);
  });
});

describe("runAggregation — timeline", () => {
  it("orders events chronologically across tracks", () => {
    const ext1 = extractFor("RFP-001", [
      fileWith("financial", {
        institution_name: "Chase",
        account_number_last4: "1234",
        account_type: "checking",
        statement_period: { start_date: "2026-01-01", end_date: "2026-01-31" },
        transactions: [
          { date: "2026-01-15", description: "Direct deposit", amount: 2500, direction: "credit" },
          { date: "2026-01-20", description: "Rent", amount: 1400, direction: "debit" },
        ],
      }, { filename: "jan.pdf" }),
    ]);
    const ext2 = extractFor("RFP-002", [
      fileWith("communications", {
        platform: "SMS",
        summary: "Argument re: spending",
        date_range: { start: "2026-02-03", end: "2026-02-05" },
        flags: { admissions: true },
        flagged_excerpts: [
          { flag_type: "admissions", date: "2026-02-04", verbatim: "I took the money" },
        ],
      }, { filename: "texts.pdf" }),
    ]);
    const ext3 = extractFor("RFP-003", [
      fileWith("medical", {
        provider_name: "Kirksville PC",
        date_range: { start: "2025-11-01", end: "2026-02-12" },
        flags: { custody_relevance: true },
      }, { filename: "records.pdf" }),
    ]);

    const result = runAggregation({ matter: MATTER, tier1Extracts: [ext1, ext2, ext3] });
    const events = result.timeline.events;
    // Events should be sorted ascending by date
    for (let i = 1; i < events.length; i++) {
      expect(events[i].date >= events[i - 1].date).toBe(true);
    }
    // Earliest event should be the medical record start (2025-11-01)
    expect(events[0].date).toBe("2025-11-01");
    // Should include transactions, flagged excerpts, statement boundaries
    const kinds = new Set(events.map((e) => e.kind));
    expect(kinds.has("financial_transaction")).toBe(true);
    expect(kinds.has("flagged_excerpt")).toBe(true);
    expect(kinds.has("medical_date_range")).toBe(true);
    expect(kinds.has("statement_period")).toBe(true);
  });

  it("skips events with unparseable dates rather than crashing", () => {
    const ext = extractFor("RFP-050", [
      fileWith("financial", {
        institution_name: "Chase",
        account_number_last4: "1234",
        transactions: [
          { date: "not-a-date", description: "bad", amount: 5, direction: "debit" },
          { date: "2026-04-01", description: "good", amount: 10, direction: "credit" },
        ],
      }, { filename: "mixed.pdf" }),
    ]);
    const result = runAggregation({ matter: MATTER, tier1Extracts: [ext] });
    const tx = result.timeline.events.filter((e) => e.kind === "financial_transaction");
    expect(tx).toHaveLength(1);
    expect(tx[0].description).toBe("good");
  });
});

describe("runAggregation — full matter", () => {
  it("walks ALL extracts, not just the most recent", () => {
    // Build five separate extracts; aggregator must see all five accounts.
    const extracts: Tier1Extract[] = [];
    for (let i = 1; i <= 5; i++) {
      extracts.push(
        extractFor(`RFP-00${i}`, [
          fileWith("financial", {
            institution_name: `Bank-${i}`,
            account_number_last4: `${1000 + i}`,
            account_type: "checking",
            statement_period: { start_date: "2026-01-01", end_date: "2026-01-31" },
            opening_balance: 100,
            closing_balance: 200,
          }, { filename: `stmt-${i}.pdf` }),
        ]),
      );
    }
    const result = runAggregation({ matter: MATTER, tier1Extracts: extracts });
    expect(result.financialPicture.accounts).toHaveLength(5);
    const last4s = result.financialPicture.accounts.map((a) => a.account_number_last4).sort();
    expect(last4s).toEqual(["1001", "1002", "1003", "1004", "1005"]);
  });

  it("produces empty-but-well-formed output for a matter with no extracts", () => {
    const result = runAggregation({
      matter: MATTER,
      tier1Extracts: [],
      nowIso: () => "2026-04-20T12:00:00.000Z",
    });
    expect(result.financialPicture.accounts).toEqual([]);
    expect(result.financialPicture.income_sources).toEqual([]);
    expect(result.financialPicture.gaps).toEqual([]);
    expect(result.timeline.events).toEqual([]);
    expect(result.summaryMarkdown).toMatch(/Tier 2 Summary/);
    expect(result.summaryMarkdown).toMatch(/No income evidence produced/);
    expect(result.flagsMarkdown).toMatch(/Tier 2 Flags/);
  });

  it("summary markdown lists income, accounts, and gaps", () => {
    const ext = extractFor("RFP-001", [
      fileWith("financial", {
        institution_name: "Chase",
        account_number_last4: "1234",
        account_type: "checking",
        statement_period: { start_date: "2026-01-01", end_date: "2026-01-31" },
        opening_balance: 1000,
        closing_balance: 1200,
      }, { filename: "jan.pdf" }),
      fileWith("income", {
        employer_name: "ACME Co",
        pay_period: { start_date: "2026-01-01", end_date: "2026-01-15" },
        gross_income: 3000,
        net_income: 2200,
      }, { filename: "paystub.pdf" }),
    ]);
    const result = runAggregation({ matter: MATTER, tier1Extracts: [ext] });
    expect(result.summaryMarkdown).toMatch(/Chase/);
    expect(result.summaryMarkdown).toMatch(/ACME Co/);
    expect(result.summaryMarkdown).toMatch(/RFP-Received requests aggregated: 1/);
  });
});
