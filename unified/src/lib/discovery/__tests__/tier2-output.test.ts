import { describe, it, expect, beforeEach, afterEach } from "vitest";
import { promises as fs } from "fs";
import { join } from "path";
import { tmpdir } from "os";
import {
  readAllRfpReceivedTier1Extracts,
  writeTier2Output,
  aggregateAndWriteTier2,
  TIER2_FINANCIAL_FILENAME,
  TIER2_TIMELINE_FILENAME,
  TIER2_FLAGS_FILENAME,
  TIER2_SUMMARY_FILENAME,
} from "../tier2-output";
import { runAggregation } from "../tier2-aggregator";
import type { Tier1Extract } from "../tier1-output";

const MATTER = {
  matter_id: "00000000-0000-0000-0000-000000000001",
  client_name: "Smith, John",
  case_name: "Smith, John - Family Law - 2026",
};

let matterRoot: string;

beforeEach(async () => {
  matterRoot = await fs.mkdtemp(join(tmpdir(), "tier2-output-test-"));
});

afterEach(async () => {
  await fs.rm(matterRoot, { recursive: true, force: true });
});

async function seedTier1Extract(
  requestDir: string,
  extract: Tier1Extract,
): Promise<void> {
  const processedDir = join(matterRoot, "RFP-Received", requestDir, "processed");
  await fs.mkdir(processedDir, { recursive: true });
  await fs.writeFile(
    join(processedDir, "tier1-extract.json"),
    JSON.stringify(extract, null, 2),
    "utf-8",
  );
}

function minimalExtract(requestId: string, extraAgent?: { agent: string; extraction: Record<string, unknown> }): Tier1Extract {
  return {
    generated_at: "2026-04-20T12:00:00.000Z",
    request_id: requestId,
    track: "rfp_received",
    files: extraAgent
      ? [
          {
            filename: "f.pdf",
            agents: [
              {
                agent: extraAgent.agent,
                extraction: extraAgent.extraction,
                responsiveness: { assessment: "responsive", notes: null },
                privilege: null,
                errors: [],
              },
            ],
            consolidated_responsiveness: { assessment: "responsive", notes: null },
            consolidated_privilege: { flagged: false, basis: null, flagged_by: null, notes: null },
          },
        ]
      : [],
    agent_runs: [],
  };
}

describe("readAllRfpReceivedTier1Extracts", () => {
  it("returns [] when RFP-Received does not exist", async () => {
    const out = await readAllRfpReceivedTier1Extracts(matterRoot);
    expect(out).toEqual([]);
  });

  it("reads every tier1-extract.json under RFP-Received/*/processed/", async () => {
    await seedTier1Extract("RFP-001", minimalExtract("RFP-001"));
    await seedTier1Extract("RFP-002", minimalExtract("RFP-002"));
    await seedTier1Extract("RFP-003", minimalExtract("RFP-003"));

    const out = await readAllRfpReceivedTier1Extracts(matterRoot);
    expect(out.map((e) => e.request_id).sort()).toEqual(["RFP-001", "RFP-002", "RFP-003"]);
  });

  it("skips request folders that have no tier1-extract.json yet", async () => {
    await seedTier1Extract("RFP-001", minimalExtract("RFP-001"));
    // RFP-002 exists as a folder but has no tier1 output yet
    await fs.mkdir(join(matterRoot, "RFP-Received", "RFP-002", "processed"), { recursive: true });

    const out = await readAllRfpReceivedTier1Extracts(matterRoot);
    expect(out.map((e) => e.request_id)).toEqual(["RFP-001"]);
  });

  it("skips malformed JSON instead of throwing", async () => {
    await seedTier1Extract("RFP-001", minimalExtract("RFP-001"));
    const bad = join(matterRoot, "RFP-Received", "RFP-002", "processed");
    await fs.mkdir(bad, { recursive: true });
    await fs.writeFile(join(bad, "tier1-extract.json"), "{not json", "utf-8");

    const out = await readAllRfpReceivedTier1Extracts(matterRoot);
    expect(out).toHaveLength(1);
    expect(out[0].request_id).toBe("RFP-001");
  });
});

describe("writeTier2Output", () => {
  it("writes all four files at matter root atomically", async () => {
    const ext = minimalExtract("RFP-001", {
      agent: "financial",
      extraction: {
        institution_name: "Chase",
        account_number_last4: "1234",
        account_type: "checking",
        statement_period: { start_date: "2026-01-01", end_date: "2026-01-31" },
        opening_balance: 1000,
        closing_balance: 1200,
      },
    });
    const result = runAggregation({
      matter: MATTER,
      tier1Extracts: [ext],
      nowIso: () => "2026-04-20T12:00:00.000Z",
    });
    const paths = await writeTier2Output({ matterRoot, result });

    expect(paths.financialPicturePath).toBe(join(matterRoot, TIER2_FINANCIAL_FILENAME));
    expect(paths.timelinePath).toBe(join(matterRoot, TIER2_TIMELINE_FILENAME));
    expect(paths.flagsPath).toBe(join(matterRoot, TIER2_FLAGS_FILENAME));
    expect(paths.summaryPath).toBe(join(matterRoot, TIER2_SUMMARY_FILENAME));

    const fp = JSON.parse(await fs.readFile(paths.financialPicturePath, "utf-8"));
    expect(fp.accounts).toHaveLength(1);
    expect(fp.accounts[0].institution_name).toBe("Chase");

    const tl = JSON.parse(await fs.readFile(paths.timelinePath, "utf-8"));
    expect(Array.isArray(tl.events)).toBe(true);

    const flags = await fs.readFile(paths.flagsPath, "utf-8");
    expect(flags).toMatch(/Tier 2 Flags/);

    const summary = await fs.readFile(paths.summaryPath, "utf-8");
    expect(summary).toMatch(/Chase/);

    // No .tmp files should be left behind
    const matterFiles = await fs.readdir(matterRoot);
    for (const f of matterFiles) {
      expect(f).not.toMatch(/\.tmp\./);
    }
  });
});

describe("aggregateAndWriteTier2", () => {
  it("end-to-end: reads tier1 outputs, writes tier2 outputs, reports counts", async () => {
    await seedTier1Extract(
      "RFP-001",
      minimalExtract("RFP-001", {
        agent: "financial",
        extraction: {
          institution_name: "Chase",
          account_number_last4: "1234",
          account_type: "checking",
          statement_period: { start_date: "2026-01-01", end_date: "2026-01-31" },
          opening_balance: 1000,
          closing_balance: 1200,
          transactions: [{ date: "2026-01-15", description: "dep", amount: 500, direction: "credit" }],
        },
      }),
    );
    await seedTier1Extract(
      "RFP-002",
      minimalExtract("RFP-002", {
        agent: "income",
        extraction: {
          employer_name: "ACME Co",
          pay_period: { start_date: "2026-01-01", end_date: "2026-01-15" },
          gross_income: 3000,
          net_income: 2200,
        },
      }),
    );

    const out = await aggregateAndWriteTier2({
      matterRoot,
      matter: MATTER,
      nowIso: () => "2026-04-20T12:00:00.000Z",
    });

    expect(out.extractCount).toBe(2);
    expect(out.eventCount).toBeGreaterThan(0);

    const fp = JSON.parse(await fs.readFile(out.paths.financialPicturePath, "utf-8"));
    expect(fp.accounts).toHaveLength(1);
    expect(fp.income_sources).toHaveLength(1);
  });

  it("handles a matter with no RFP-Received data without throwing", async () => {
    const out = await aggregateAndWriteTier2({
      matterRoot,
      matter: MATTER,
      nowIso: () => "2026-04-20T12:00:00.000Z",
    });
    expect(out.extractCount).toBe(0);
    expect(out.eventCount).toBe(0);
    const fp = JSON.parse(await fs.readFile(out.paths.financialPicturePath, "utf-8"));
    expect(fp.accounts).toEqual([]);
  });
});
