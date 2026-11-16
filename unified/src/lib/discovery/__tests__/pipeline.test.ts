import { describe, it, expect, beforeEach, afterEach, vi } from "vitest";
import { promises as fs } from "fs";
import { join } from "path";
import { tmpdir } from "os";
import { runTier1Pipeline } from "../pipeline";
import type { OcrGateDeps } from "../ocr-gate";
import type { ClassifyAiCaller } from "../classifier";
import type { AgentAiCaller } from "../agents/shared";

let root: string;

beforeEach(async () => {
  root = await fs.mkdtemp(join(tmpdir(), "tier1-pipeline-test-"));
});

afterEach(async () => {
  await fs.rm(root, { recursive: true, force: true });
});

function makeOcrDeps(overrides: Partial<OcrGateDeps> = {}): OcrGateDeps {
  return {
    extractTextPdf: vi.fn().mockResolvedValue({ text: "x".repeat(5000), pageCount: 3 }),
    extractTextDocx: vi.fn().mockResolvedValue("docx body content " .repeat(50)),
    ocrPdf: vi.fn().mockResolvedValue({ text: "", meanConfidence: 0 }),
    writeSidecar: vi.fn().mockImplementation(async (p) => `${p}.ocr.txt`),
    ...overrides,
  };
}

async function seedRawFolder(files: Array<{ name: string; content?: string }>, sub = "raw"): Promise<void> {
  const dir = join(root, sub);
  await fs.mkdir(dir, { recursive: true });
  for (const f of files) {
    await fs.writeFile(join(dir, f.name), f.content ?? "sample", "utf-8");
  }
}

describe("runTier1Pipeline", () => {
  it("received track — end to end: OCR → classify → agents → tier1 output written", async () => {
    await seedRawFolder([
      { name: "stmt.pdf", content: "%PDF fake" },
      { name: "letter.pdf", content: "%PDF fake" },
    ]);

    const classifyCaller: ClassifyAiCaller = vi.fn(async ({ userPrompt }) => {
      if (userPrompt.includes("stmt.pdf"))
        return { doc_types: ["bank_statement"], confidence: "high" };
      return { doc_types: ["correspondence"], confidence: "medium" };
    });

    const agentCalls: string[] = [];
    const agentCaller: AgentAiCaller = vi.fn(async ({ userPrompt }) => {
      const m = userPrompt.match(/<filename>([^<]+)<\/filename>/);
      const filename = m ? m[1] : "?";
      const inFinancialPrompt = userPrompt.length > 0 && /financial/i.test(userPrompt);
      agentCalls.push(filename);
      if (filename === "stmt.pdf" && inFinancialPrompt) {
        return {
          institution_name: "Chase",
          account_number_last4: "1234",
          responsiveness: { assessment: "responsive", notes: "matches" },
        };
      }
      return {
        responsiveness: { assessment: "responsive", notes: "letter body" },
      };
    });

    const result = await runTier1Pipeline({
      requestDir: root,
      requestId: "RFP-001",
      track: "rfp_received",
      matterName: "Smith v. Smith",
      preamble: "Plaintiff requests...",
      requestText: "Produce all bank statements and correspondence for Q1 2026.",
      ocrDeps: makeOcrDeps(),
      classifyCaller,
      agentCaller,
      nowIso: () => "2026-04-20T12:00:00.000Z",
    });

    expect(result.filesProcessed).toBe(2);
    expect(result.hasPrivilegeFlag).toBe(false);
    expect(result.extractPath).toBe(join(root, "processed", "tier1-extract.json"));
    expect(result.summaryPath).toBe(join(root, "processed", "tier1-summary.md"));

    const ej = JSON.parse(await fs.readFile(result.extractPath, "utf-8"));
    expect(ej.request_id).toBe("RFP-001");
    expect(ej.track).toBe("rfp_received");
    const filenames = ej.files.map((f: { filename: string }) => f.filename).sort();
    expect(filenames).toEqual(["letter.pdf", "stmt.pdf"]);

    const md = await fs.readFile(result.summaryPath, "utf-8");
    expect(md).toMatch(/# Tier 1 Summary — RFP-001/);
    expect(md).toMatch(/### stmt\.pdf/);
    expect(md).toMatch(/### letter\.pdf/);
  });

  it("skips sidecar, tmp, and protected files in the raw folder", async () => {
    await seedRawFolder([
      { name: "a.pdf" },
      { name: "a.pdf.ocr.txt" },
      { name: ".hidden" },
      { name: "x.tmp.foo" },
      { name: "tier1-stub.json" },
      { name: "manifest.json" },
    ]);
    const classifyCaller: ClassifyAiCaller = vi
      .fn()
      .mockResolvedValue({ doc_types: ["unknown"], confidence: "low" });
    const agentCaller: AgentAiCaller = vi.fn().mockResolvedValue({
      responsiveness: { assessment: "non_responsive", notes: null },
    });
    const result = await runTier1Pipeline({
      requestDir: root,
      requestId: "RFP-002",
      track: "rfp_received",
      matterName: null,
      preamble: null,
      requestText: null,
      ocrDeps: makeOcrDeps(),
      classifyCaller,
      agentCaller,
    });
    expect(result.filesProcessed).toBe(1);
    expect(result.files.map((f) => f.filename)).toEqual(["a.pdf"]);
  });

  it("empty raw folder still writes tier1 output (empty extract)", async () => {
    await fs.mkdir(join(root, "raw"), { recursive: true });
    const result = await runTier1Pipeline({
      requestDir: root,
      requestId: "RFP-003",
      track: "rfp_received",
      matterName: null,
      preamble: null,
      requestText: null,
      ocrDeps: makeOcrDeps(),
      classifyCaller: vi.fn(),
      agentCaller: vi.fn(),
    });
    expect(result.filesProcessed).toBe(0);
    const ej = JSON.parse(await fs.readFile(result.extractPath, "utf-8"));
    expect(ej.files).toEqual([]);
    expect(ej.agent_runs).toEqual([]);
  });

  it("propagates privilege flag from agent to consolidated_privilege on served track", async () => {
    // Served track: source folder is uploads/, output is requestDir itself.
    const uploadsDir = join(root, "uploads");
    await fs.mkdir(uploadsDir, { recursive: true });
    await fs.writeFile(join(uploadsDir, "memo.pdf"), "%PDF fake", "utf-8");

    // Seed a manifest so updateUpload / markPrivilegeFlag can write.
    const manifest = {
      request_id: "RFP-010",
      track: "rfp_served",
      request_text: null,
      preamble_ref: null,
      status: "incomplete",
      uploads: [
        {
          filename: "memo.pdf",
          uploaded_at: "2026-04-20T10:00:00Z",
          uploaded_by: "client",
          disposition: "uploaded",
          ai_quality_check: { passed: true, notes: null },
          ai_responsiveness_check: { assessment: null, notes: null, checked_at: null },
          privilege_flag: {
            flagged: false,
            basis: null,
            flagged_by: null,
            flagged_at: null,
            resolved: null,
            resolved_by: null,
            resolved_at: null,
            privilege_log_entry: null,
          },
        },
      ],
      client_confirmation: { confirmed: true, confirmed_at: null, additional_docs_noted: null },
      firm_review: {
        status: "pending",
        reviewed_by: null,
        reviewed_at: null,
        approved_for_production: false,
      },
      last_updated: new Date().toISOString(),
    };
    await fs.writeFile(join(root, "manifest.json"), JSON.stringify(manifest), "utf-8");

    const classifyCaller: ClassifyAiCaller = vi
      .fn()
      .mockResolvedValue({ doc_types: ["legal_document"], confidence: "high" });
    const agentCaller: AgentAiCaller = vi.fn().mockResolvedValue({
      document_type: "internal memo",
      responsiveness: { assessment: "responsive", notes: "within scope" },
      privilege: {
        flagged: true,
        basis: "Attorney Work Product",
        notes: "appears to be attorney memo",
      },
    });

    const result = await runTier1Pipeline({
      requestDir: root,
      requestId: "RFP-010",
      track: "rfp_served",
      matterName: "Smith v. Smith",
      preamble: null,
      requestText: "Produce all documents.",
      ocrDeps: makeOcrDeps(),
      classifyCaller,
      agentCaller,
    });

    expect(result.hasPrivilegeFlag).toBe(true);
    expect(result.files[0].privilegeFlagged).toBe(true);
    expect(result.files[0].privilegeBasis).toBe("Attorney Work Product");
    expect(result.extractPath).toBe(join(root, "tier1-extract.json"));

    // manifest should now have the privilege flag recorded
    const m2 = JSON.parse(await fs.readFile(join(root, "manifest.json"), "utf-8"));
    expect(m2.uploads[0].privilege_flag.flagged).toBe(true);
    expect(m2.uploads[0].privilege_flag.basis).toBe("Attorney Work Product");
    expect(m2.uploads[0].ai_responsiveness_check.assessment).toBe("responsive");
  });

  it("missing raw folder returns filesProcessed=0 without throwing", async () => {
    // no raw/ folder created
    const result = await runTier1Pipeline({
      requestDir: root,
      requestId: "RFP-999",
      track: "rfp_received",
      matterName: null,
      preamble: null,
      requestText: null,
      ocrDeps: makeOcrDeps(),
      classifyCaller: vi.fn(),
      agentCaller: vi.fn(),
    });
    expect(result.filesProcessed).toBe(0);
    expect(result.extractPath).toBe(join(root, "processed", "tier1-extract.json"));
  });
});
