/**
 * Tier 1 Pipeline Orchestrator — PROCESSING-SPEC §§3, 4.1, 4.2, 4.6.
 *
 * Runs OCR gate → classifier → specialist agents → tier1 output for every
 * file in a request folder. Writes per-file results to manifest.json (for
 * served tracks) and writes tier1-extract.json + tier1-summary.md to the
 * appropriate subfolder.
 *
 * This module does NOT update rfp_tier1_jobs or rfp_requests rows — that
 * belongs to the route layer / runner, which calls runTier1Pipeline and
 * then persists the outcome.
 */

import { promises as fs } from "fs";
import { join } from "path";
import type { DocType, PrivilegeBasis, Track } from "./rfp-types";
import {
  defaultOcrGateDeps,
  runOcrGate,
  type OcrGateDeps,
} from "./ocr-gate";
import {
  classifyFile,
  defaultClassifyCaller,
  type ClassifyAiCaller,
} from "./classifier";
import { runAllAgents } from "./agents";
import {
  defaultAgentCaller,
  isServedTrack,
  type AgentAiCaller,
  type AgentContext,
  type AgentFileInput,
  type ResponsivenessValue,
} from "./agents/shared";
import {
  buildTier1Extract,
  buildTier1Summary,
  writeTier1Output,
} from "./tier1-output";
import {
  markPrivilegeFlag,
  setClassifierResult,
  setOcrGateResult,
  updateUpload,
} from "./rfp-manifest";

export interface RunPipelineArgs {
  requestDir: string;
  requestId: string;
  track: Track;
  matterName: string | null;
  preamble: string | null;
  requestText: string | null;
  /** Override default raw-folder (received: "raw", served: "uploads"). */
  rawSubfolder?: string;
  /**
   * Override default output folder (received: "processed" under requestDir,
   * served: requestDir itself).
   */
  outputSubfolder?: string;
  ocrDeps?: OcrGateDeps;
  classifyCaller?: ClassifyAiCaller;
  agentCaller?: AgentAiCaller;
  nowIso?: () => string; // for testing
}

export interface PipelineFileReport {
  filename: string;
  ocrSkipped: boolean;
  ocrNeedsReview: boolean;
  ocrSidecarPath: string | null;
  docTypes: DocType[];
  responsiveness: ResponsivenessValue;
  privilegeFlagged: boolean;
  privilegeBasis: PrivilegeBasis | null;
  agentErrorCount: number;
}

export interface PipelineResult {
  requestId: string;
  track: Track;
  filesProcessed: number;
  filesWithErrors: number;
  hasPrivilegeFlag: boolean;
  extractPath: string;
  summaryPath: string;
  files: PipelineFileReport[];
}

function defaultRawSubfolder(track: Track): string {
  return isServedTrack(track) ? "uploads" : "raw";
}

function defaultOutputSubfolder(track: Track): string | null {
  return isServedTrack(track) ? null : "processed";
}

async function readTextFromFile(
  filePath: string,
  sidecarPath: string | null,
  ocrDeps: OcrGateDeps,
): Promise<string> {
  if (sidecarPath) {
    try {
      return await fs.readFile(sidecarPath, "utf-8");
    } catch {
      // fall through to direct extraction
    }
  }
  const lower = filePath.toLowerCase();
  if (lower.endsWith(".pdf")) {
    try {
      const r = await ocrDeps.extractTextPdf(filePath);
      return r.text;
    } catch {
      return "";
    }
  }
  if (lower.endsWith(".docx")) {
    try {
      return await ocrDeps.extractTextDocx(filePath);
    } catch {
      return "";
    }
  }
  if (lower.endsWith(".txt")) {
    try {
      return await fs.readFile(filePath, "utf-8");
    } catch {
      return "";
    }
  }
  return "";
}

export async function runTier1Pipeline(args: RunPipelineArgs): Promise<PipelineResult> {
  const ocrDeps = args.ocrDeps ?? defaultOcrGateDeps;
  const classifyCaller = args.classifyCaller ?? defaultClassifyCaller;
  const agentCaller = args.agentCaller ?? defaultAgentCaller;
  const nowIso = args.nowIso ?? (() => new Date().toISOString());

  const rawFolder = join(args.requestDir, args.rawSubfolder ?? defaultRawSubfolder(args.track));
  const outputSub = args.outputSubfolder ?? defaultOutputSubfolder(args.track);
  const outputFolder = outputSub === null || outputSub === "" ? args.requestDir : join(args.requestDir, outputSub);

  let fileList: string[] = [];
  try {
    fileList = await fs.readdir(rawFolder);
  } catch {
    fileList = [];
  }

  const candidates = fileList.filter(
    (f) =>
      !f.endsWith(".ocr.txt") &&
      !f.startsWith(".") &&
      !f.includes(".tmp.") &&
      f !== "tier1-extract.json" &&
      f !== "tier1-summary.md" &&
      f !== "tier1-stub.json" &&
      f !== "manifest.json",
  );

  const agentInputs: AgentFileInput[] = [];
  const fileReports: PipelineFileReport[] = [];

  for (const filename of candidates) {
    const filePath = join(rawFolder, filename);
    const fileType = filename.toLowerCase().split(".").pop() ?? "";
    const report: PipelineFileReport = {
      filename,
      ocrSkipped: true,
      ocrNeedsReview: false,
      ocrSidecarPath: null,
      docTypes: [],
      responsiveness: "non_responsive",
      privilegeFlagged: false,
      privilegeBasis: null,
      agentErrorCount: 0,
    };

    const ocrResult = await runOcrGate(filePath, ocrDeps);
    report.ocrSkipped = ocrResult.skipped;
    report.ocrNeedsReview = ocrResult.needsHumanReview;
    report.ocrSidecarPath = ocrResult.sidecarPath;

    const text = await readTextFromFile(filePath, ocrResult.sidecarPath, ocrDeps);

    const classification = await classifyFile(
      { filename, fileType, firstWords: text },
      classifyCaller,
    );
    report.docTypes = classification.docTypes;

    agentInputs.push({
      filename,
      filePath,
      sidecarPath: ocrResult.sidecarPath,
      docTypes: classification.docTypes,
      firstWords: text,
      fileType,
    });
    fileReports.push(report);

    // Served tracks record per-file results in manifest.uploads. Received
    // tracks don't — their raw/ files aren't tracked per-file in the
    // manifest. We attempt the write; missing uploads are a no-op.
    if (isServedTrack(args.track)) {
      try {
        await setOcrGateResult(args.requestDir, filename, {
          needsHumanReview: ocrResult.needsHumanReview,
          ocrSidecarPath: ocrResult.sidecarPath,
        });
      } catch {
        /* not in manifest.uploads — skip */
      }
      try {
        await setClassifierResult(args.requestDir, filename, {
          docTypes: classification.docTypes,
          confidence: classification.confidence,
          notes: classification.notes,
        });
      } catch {
        /* skip */
      }
    }
  }

  const agentCtx: AgentContext = {
    requestText: args.requestText,
    preamble: args.preamble,
    track: args.track,
    matterName: args.matterName,
  };
  const agentResults = await runAllAgents(agentInputs, agentCtx, agentCaller);

  const extract = buildTier1Extract({
    requestId: args.requestId,
    track: args.track,
    allFilenames: candidates,
    agentResults,
  });
  const summary = buildTier1Summary(extract);

  const { extractPath, summaryPath } = await writeTier1Output({
    requestDir: outputFolder,
    extract,
    summaryMarkdown: summary,
  });

  let hasPrivilegeFlag = false;
  let filesWithErrors = 0;
  for (const f of extract.files) {
    const report = fileReports.find((r) => r.filename === f.filename);
    if (report) {
      report.responsiveness = f.consolidated_responsiveness.assessment;
      report.privilegeFlagged = f.consolidated_privilege.flagged;
      report.privilegeBasis = f.consolidated_privilege.basis;
      report.agentErrorCount = f.agents.reduce((n, a) => n + a.errors.length, 0);
      if (report.agentErrorCount > 0) filesWithErrors++;
    }
    if (f.consolidated_privilege.flagged) hasPrivilegeFlag = true;

    if (isServedTrack(args.track)) {
      try {
        await updateUpload(args.requestDir, f.filename, {
          ai_responsiveness_check: {
            assessment: f.consolidated_responsiveness.assessment,
            notes: f.consolidated_responsiveness.notes,
            checked_at: nowIso(),
          },
        });
      } catch {
        /* not in manifest.uploads */
      }
      if (f.consolidated_privilege.flagged && f.consolidated_privilege.basis) {
        try {
          await markPrivilegeFlag(args.requestDir, f.filename, {
            basis: f.consolidated_privilege.basis,
            flaggedBy: f.consolidated_privilege.flagged_by ?? "tier1-pipeline",
            flaggedAt: nowIso(),
            notes: f.consolidated_privilege.notes,
          });
        } catch {
          /* skip */
        }
      }
    }
  }

  return {
    requestId: args.requestId,
    track: args.track,
    filesProcessed: candidates.length,
    filesWithErrors,
    hasPrivilegeFlag,
    extractPath,
    summaryPath,
    files: fileReports,
  };
}
