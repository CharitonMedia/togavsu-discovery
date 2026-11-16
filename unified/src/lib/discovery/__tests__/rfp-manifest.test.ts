import { describe, it, expect, beforeEach, afterEach } from "vitest";
import { promises as fs } from "fs";
import { join } from "path";
import { tmpdir } from "os";
import {
  initManifest,
  readManifest,
  writeManifest,
  addUpload,
  setClientConfirmation,
  setFirmReview,
  markPrivilegeFlag,
  resolvePrivilegeFlag,
  setOcrGateResult,
  setClassifierResult,
} from "../rfp-manifest";
import type { ManifestUpload } from "../rfp-types";

let requestDir: string;

beforeEach(async () => {
  requestDir = await fs.mkdtemp(join(tmpdir(), "rfp-manifest-test-"));
});

afterEach(async () => {
  await fs.rm(requestDir, { recursive: true, force: true });
});

function blankUpload(filename: string): ManifestUpload {
  return {
    filename,
    uploaded_at: "2026-04-18T14:00:00-05:00",
    uploaded_by: "client",
    disposition: "uploaded",
    ai_quality_check: { passed: true, notes: null },
    ai_responsiveness_check: { assessment: "responsive", notes: null, checked_at: null },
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
  };
}

describe("manifest init + round-trip", () => {
  it("initManifest produces spec-compliant empty manifest", () => {
    const m = initManifest({ requestId: "RFP-001", track: "rfp_served" });
    expect(m.request_id).toBe("RFP-001");
    expect(m.track).toBe("rfp_served");
    expect(m.status).toBe("incomplete");
    expect(m.uploads).toEqual([]);
    expect(m.client_confirmation.confirmed).toBe(false);
    expect(m.firm_review.status).toBe("pending");
    expect(m.preamble_ref).toBe("_matter-index.json#preamble");
  });

  it("write + read returns identical data (ignoring last_updated)", async () => {
    const m = initManifest({ requestId: "RFP-002", track: "rfp_served" });
    await writeManifest(requestDir, m);
    const r = await readManifest(requestDir);
    expect(r.request_id).toBe("RFP-002");
    expect(r.uploads).toEqual([]);
  });

  it("addUpload appends upload entries", async () => {
    await writeManifest(requestDir, initManifest({ requestId: "RFP-003", track: "rfp_served" }));
    await addUpload(requestDir, blankUpload("a.pdf"));
    await addUpload(requestDir, blankUpload("b.pdf"));
    const r = await readManifest(requestDir);
    expect(r.uploads.map((u) => u.filename)).toEqual(["a.pdf", "b.pdf"]);
  });

  it("setClientConfirmation flips status from incomplete to client-confirmed", async () => {
    await writeManifest(requestDir, initManifest({ requestId: "RFP-004", track: "rfp_served" }));
    const m = await setClientConfirmation(requestDir, {
      confirmedAt: "2026-04-18T15:00:00-05:00",
    });
    expect(m.status).toBe("client-confirmed");
    expect(m.client_confirmation.confirmed).toBe(true);
  });

  it("setFirmReview approved sets approved status and firm_review.approved", async () => {
    await writeManifest(requestDir, initManifest({ requestId: "RFP-005", track: "rfp_served" }));
    const m = await setFirmReview(requestDir, {
      reviewedBy: "pnolan",
      reviewedAt: "2026-04-18T16:00:00-05:00",
      approvedForProduction: true,
    });
    expect(m.status).toBe("approved");
    expect(m.firm_review.approved_for_production).toBe(true);
    expect(m.firm_review.status).toBe("approved");
  });
});

describe("privilege flag state transitions", () => {
  beforeEach(async () => {
    await writeManifest(requestDir, initManifest({ requestId: "RFP-010", track: "rfp_served" }));
    await addUpload(requestDir, blankUpload("memo.pdf"));
  });

  it("markPrivilegeFlag sets flag fields", async () => {
    const m = await markPrivilegeFlag(requestDir, "memo.pdf", {
      basis: "Attorney-Client Communication",
      flaggedBy: "classifier-agent",
      flaggedAt: "2026-04-18T17:00:00-05:00",
      notes: "appears to be attorney memo",
    });
    const upload = m.uploads[0];
    expect(upload.privilege_flag.flagged).toBe(true);
    expect(upload.privilege_flag.basis).toBe("Attorney-Client Communication");
    expect(upload.privilege_flag.resolved).toBeNull();
  });

  it("resolvePrivilegeFlag withhold sets disposition=withheld", async () => {
    await markPrivilegeFlag(requestDir, "memo.pdf", {
      basis: "Attorney Work Product",
      flaggedBy: "agent",
      flaggedAt: "2026-04-18T17:00:00-05:00",
    });
    const m = await resolvePrivilegeFlag(requestDir, "memo.pdf", {
      resolution: "withhold",
      resolvedBy: "pnolan",
      resolvedAt: "2026-04-18T17:30:00-05:00",
      privilegeLogEntry: 1,
    });
    expect(m.uploads[0].disposition).toBe("withheld");
    expect(m.uploads[0].privilege_flag.resolved).toBe("withhold");
    expect(m.uploads[0].privilege_flag.privilege_log_entry).toBe(1);
  });

  it("resolvePrivilegeFlag produce clears resolution without changing disposition", async () => {
    await markPrivilegeFlag(requestDir, "memo.pdf", {
      basis: "Other",
      flaggedBy: "agent",
      flaggedAt: "2026-04-18T17:00:00-05:00",
    });
    const m = await resolvePrivilegeFlag(requestDir, "memo.pdf", {
      resolution: "produce",
      resolvedBy: "pnolan",
      resolvedAt: "2026-04-18T17:30:00-05:00",
    });
    expect(m.uploads[0].disposition).toBe("uploaded");
    expect(m.uploads[0].privilege_flag.resolved).toBe("produce");
  });

  it("resolving an unflagged upload throws", async () => {
    await expect(
      resolvePrivilegeFlag(requestDir, "memo.pdf", {
        resolution: "produce",
        resolvedBy: "pnolan",
        resolvedAt: "2026-04-18T17:30:00-05:00",
      }),
    ).rejects.toThrow(/not currently flagged/);
  });
});

describe("setOcrGateResult (Phase 2 §C1)", () => {
  beforeEach(async () => {
    await writeManifest(requestDir, initManifest({ requestId: "RFP-020", track: "rfp_received" }));
    await addUpload(requestDir, blankUpload("scan.pdf"));
  });

  it("records needs_human_review + ocr_sidecar_path on the target upload", async () => {
    const m = await setOcrGateResult(requestDir, "scan.pdf", {
      needsHumanReview: false,
      ocrSidecarPath: "/nas/scan.pdf.ocr.txt",
    });
    expect(m.uploads[0].needs_human_review).toBe(false);
    expect(m.uploads[0].ocr_sidecar_path).toBe("/nas/scan.pdf.ocr.txt");
  });

  it("can flag for human review with a null sidecar (OCR failed)", async () => {
    const m = await setOcrGateResult(requestDir, "scan.pdf", {
      needsHumanReview: true,
      ocrSidecarPath: null,
    });
    expect(m.uploads[0].needs_human_review).toBe(true);
    expect(m.uploads[0].ocr_sidecar_path).toBeNull();
  });

  it("throws if upload not found", async () => {
    await expect(
      setOcrGateResult(requestDir, "ghost.pdf", {
        needsHumanReview: false,
        ocrSidecarPath: null,
      }),
    ).rejects.toThrow(/upload "ghost\.pdf" not found/);
  });
});

describe("setClassifierResult (Phase 2 §C2)", () => {
  beforeEach(async () => {
    await writeManifest(requestDir, initManifest({ requestId: "RFP-021", track: "rfp_received" }));
    await addUpload(requestDir, blankUpload("checking_march.pdf"));
  });

  it("records doc_types, confidence, and notes on the target upload", async () => {
    const m = await setClassifierResult(requestDir, "checking_march.pdf", {
      docTypes: ["bank_statement"],
      confidence: "high",
      notes: "Chase checking statement for account ending 1234.",
    });
    expect(m.uploads[0].doc_types).toEqual(["bank_statement"]);
    expect(m.uploads[0].classifier_confidence).toBe("high");
    expect(m.uploads[0].classifier_notes).toBe("Chase checking statement for account ending 1234.");
  });

  it("supports multi-tag classifications", async () => {
    const m = await setClassifierResult(requestDir, "checking_march.pdf", {
      docTypes: ["tax_return", "paystub"],
      confidence: "medium",
      notes: null,
    });
    expect(m.uploads[0].doc_types).toEqual(["tax_return", "paystub"]);
    expect(m.uploads[0].classifier_notes).toBeNull();
  });

  it("throws if upload not found", async () => {
    await expect(
      setClassifierResult(requestDir, "ghost.pdf", {
        docTypes: ["unknown"],
        confidence: "low",
        notes: null,
      }),
    ).rejects.toThrow(/upload "ghost\.pdf" not found/);
  });
});
