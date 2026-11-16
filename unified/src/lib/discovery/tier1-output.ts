/**
 * Tier 1 output assembly — PROCESSING-SPEC §4.6.
 *
 * Consolidates per-agent results into two files per request folder:
 *   - tier1-extract.json — structured, machine-readable
 *   - tier1-summary.md   — human-readable, attorney-facing
 *
 * Also produces a `ManifestResponsivenessRollup` the pipeline uses to write
 * responsiveness + privilege flags into manifest.json. The rollup itself
 * doesn't write anything — the pipeline in C4 calls `updateUpload` /
 * `markPrivilegeFlag` using these values.
 */

import { promises as fs } from "fs";
import { join, dirname } from "path";
import { randomUUID } from "crypto";
import type {
  AgentFileResult,
  AgentResult,
  AgentResponsiveness,
  ResponsivenessValue,
} from "./agents/shared";
import type { PrivilegeBasis, Track } from "./rfp-types";

export interface Tier1ExtractFile {
  filename: string;
  agents: Array<{
    agent: string;
    extraction: Record<string, unknown>;
    responsiveness: AgentResponsiveness;
    privilege: AgentFileResult["privilege"];
    errors: string[];
  }>;
  consolidated_responsiveness: AgentResponsiveness;
  consolidated_privilege: {
    flagged: boolean;
    basis: PrivilegeBasis | null;
    flagged_by: string | null; // agent name that raised the first flag
    notes: string | null;
  };
}

export interface Tier1Extract {
  generated_at: string;
  request_id: string;
  track: Track;
  files: Tier1ExtractFile[];
  agent_runs: Array<{ track: string; file_count: number }>;
}

/**
 * Responsiveness ranking for consolidation. Higher = more responsive.
 * When a file runs through multiple agents we take the most favorable
 * judgment (responsive beats partially_responsive beats scope_flag beats
 * non_responsive). Rationale: responsiveness is a yes-or-no question about a
 * single file against a single request; divergent verdicts mean some agent
 * saw relevance the others missed.
 */
const RESPONSIVENESS_RANK: Record<ResponsivenessValue, number> = {
  responsive: 4,
  partially_responsive: 3,
  scope_flag: 2,
  non_responsive: 1,
};

function consolidateResponsiveness(
  perAgent: AgentResponsiveness[],
): AgentResponsiveness {
  if (perAgent.length === 0) {
    return { assessment: "non_responsive", notes: "no agents ran against this file" };
  }
  let best = perAgent[0];
  for (const r of perAgent.slice(1)) {
    if (RESPONSIVENESS_RANK[r.assessment] > RESPONSIVENESS_RANK[best.assessment]) {
      best = r;
    }
  }
  return best;
}

function consolidatePrivilege(
  perAgent: AgentFileResult[],
): Tier1ExtractFile["consolidated_privilege"] {
  // First agent that raises a valid privilege flag wins. Others' notes are
  // preserved in tier1-extract.json but the manifest only carries one basis.
  for (const r of perAgent) {
    if (r.privilege && r.privilege.flagged) {
      return {
        flagged: true,
        basis: r.privilege.basis,
        flagged_by: r.agent,
        notes: r.privilege.notes,
      };
    }
  }
  return { flagged: false, basis: null, flagged_by: null, notes: null };
}

export interface BuildTier1ExtractArgs {
  requestId: string;
  track: Track;
  allFilenames: string[]; // every file that went through Tier 1, even if no agent matched
  agentResults: AgentResult[];
}

export function buildTier1Extract(args: BuildTier1ExtractArgs): Tier1Extract {
  const byFile = new Map<string, AgentFileResult[]>();
  for (const fname of args.allFilenames) {
    byFile.set(fname, []);
  }
  for (const run of args.agentResults) {
    for (const f of run.files) {
      if (!byFile.has(f.filename)) byFile.set(f.filename, []);
      byFile.get(f.filename)!.push(f);
    }
  }

  const files: Tier1ExtractFile[] = [];
  for (const [filename, perAgent] of byFile.entries()) {
    files.push({
      filename,
      agents: perAgent.map((r) => ({
        agent: r.agent,
        extraction: r.extraction,
        responsiveness: r.responsiveness,
        privilege: r.privilege,
        errors: r.errors,
      })),
      consolidated_responsiveness: consolidateResponsiveness(
        perAgent.map((r) => r.responsiveness),
      ),
      consolidated_privilege: consolidatePrivilege(perAgent),
    });
  }

  return {
    generated_at: new Date().toISOString(),
    request_id: args.requestId,
    track: args.track,
    files,
    agent_runs: args.agentResults.map((r) => ({ track: r.track, file_count: r.files.length })),
  };
}

export function buildTier1Summary(extract: Tier1Extract): string {
  const lines: string[] = [];
  lines.push(`# Tier 1 Summary — ${extract.request_id}`);
  lines.push("");
  lines.push(`Track: \`${extract.track}\``);
  lines.push(`Generated: ${extract.generated_at}`);
  lines.push("");
  lines.push(`## Agents that ran`);
  if (extract.agent_runs.length === 0) {
    lines.push("- (none — no files matched any track)");
  } else {
    for (const ar of extract.agent_runs) {
      lines.push(`- **${ar.track}** — ${ar.file_count} file(s)`);
    }
  }
  lines.push("");
  lines.push(`## Per-file results`);
  if (extract.files.length === 0) {
    lines.push("- (no files processed)");
  }
  for (const f of extract.files) {
    lines.push("");
    lines.push(`### ${f.filename}`);
    lines.push("");
    lines.push(`- Responsiveness: **${f.consolidated_responsiveness.assessment}**`);
    if (f.consolidated_responsiveness.notes) {
      lines.push(`  - ${f.consolidated_responsiveness.notes}`);
    }
    if (f.consolidated_privilege.flagged) {
      lines.push(
        `- **Privilege flag:** \`${f.consolidated_privilege.basis ?? "Other"}\` — raised by ${f.consolidated_privilege.flagged_by ?? "(agent)"}`,
      );
      if (f.consolidated_privilege.notes) {
        lines.push(`  - ${f.consolidated_privilege.notes}`);
      }
      lines.push(`  - *Patrick review required before any further action.*`);
    }
    if (f.agents.length === 0) {
      lines.push(`- No specialist agent matched this file's doc_types.`);
      continue;
    }
    lines.push(`- Agents that saw this file: ${f.agents.map((a) => a.agent).join(", ")}`);
    for (const a of f.agents) {
      if (a.errors.length > 0) {
        lines.push(`  - \`${a.agent}\` errors: ${a.errors.join("; ")}`);
      }
    }
  }
  return lines.join("\n") + "\n";
}

/** Atomic write of a JSON payload into a request directory. */
async function writeAtomicJson(targetPath: string, payload: unknown): Promise<void> {
  const tmp = join(dirname(targetPath), `.${targetPath.split("/").pop()}.tmp.${randomUUID()}`);
  await fs.mkdir(dirname(targetPath), { recursive: true });
  await fs.writeFile(tmp, JSON.stringify(payload, null, 2), "utf-8");
  await fs.rename(tmp, targetPath);
}

async function writeAtomicText(targetPath: string, content: string): Promise<void> {
  const tmp = join(dirname(targetPath), `.${targetPath.split("/").pop()}.tmp.${randomUUID()}`);
  await fs.mkdir(dirname(targetPath), { recursive: true });
  await fs.writeFile(tmp, content, "utf-8");
  await fs.rename(tmp, targetPath);
}

export interface WriteTier1OutputArgs {
  requestDir: string;
  extract: Tier1Extract;
  summaryMarkdown: string;
}

/**
 * Writes tier1-extract.json and tier1-summary.md into the request directory.
 * Both writes are atomic (tmp + rename). Request directory is created if
 * missing (NAS may lazily provision).
 */
export async function writeTier1Output(args: WriteTier1OutputArgs): Promise<{
  extractPath: string;
  summaryPath: string;
}> {
  const extractPath = join(args.requestDir, "tier1-extract.json");
  const summaryPath = join(args.requestDir, "tier1-summary.md");
  await writeAtomicJson(extractPath, args.extract);
  await writeAtomicText(summaryPath, args.summaryMarkdown);
  return { extractPath, summaryPath };
}
