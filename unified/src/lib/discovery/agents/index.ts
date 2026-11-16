/**
 * Tier 1 agent router — PROCESSING-SPEC §4.2.
 *
 * Given a list of classified files + the request context, dispatch each file
 * to every specialist track whose doc-type set intersects the file's
 * classifier tags. A file tagged [tax_return, correspondence] goes to both
 * the income and communications agents — both run against the same file.
 *
 * Output: one `AgentResult` per track that had at least one matching file.
 */

import { ASSET_LIABILITY_SPEC } from "./asset-liability";
import { COMMUNICATIONS_SPEC } from "./communications";
import { DOCUMENTS_SPEC } from "./documents";
import { EVIDENCE_SPEC } from "./evidence";
import { FINANCIAL_SPEC } from "./financial";
import { INCOME_SPEC } from "./income";
import { MEDICAL_SPEC } from "./medical";
import {
  filesForTrack,
  runTrackAgent,
  type AgentAiCaller,
  type AgentContext,
  type AgentFileInput,
  type AgentResult,
  type TrackSpec,
} from "./shared";

export const ALL_TRACKS: readonly TrackSpec[] = [
  FINANCIAL_SPEC,
  INCOME_SPEC,
  ASSET_LIABILITY_SPEC,
  COMMUNICATIONS_SPEC,
  EVIDENCE_SPEC,
  MEDICAL_SPEC,
  DOCUMENTS_SPEC,
];

export async function runAllAgents(
  files: AgentFileInput[],
  ctx: AgentContext,
  caller?: AgentAiCaller,
): Promise<AgentResult[]> {
  const results: AgentResult[] = [];
  for (const spec of ALL_TRACKS) {
    const matched = filesForTrack(spec, files);
    if (matched.length === 0) continue;
    results.push(await runTrackAgent(spec, matched, ctx, caller));
  }
  return results;
}

/**
 * Dispatch plan — diagnostic view. Returns a map of track-name → filenames
 * that would be sent to that track. Useful for pipeline logging and tests.
 * Does not call any agents.
 */
export function dispatchPlan(files: AgentFileInput[]): Record<string, string[]> {
  const out: Record<string, string[]> = {};
  for (const spec of ALL_TRACKS) {
    out[spec.name] = filesForTrack(spec, files).map((f) => f.filename);
  }
  return out;
}

export {
  ASSET_LIABILITY_SPEC,
  COMMUNICATIONS_SPEC,
  DOCUMENTS_SPEC,
  EVIDENCE_SPEC,
  FINANCIAL_SPEC,
  INCOME_SPEC,
  MEDICAL_SPEC,
};
