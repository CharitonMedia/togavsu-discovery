/**
 * Tier 2 output — reads all `tier1-extract.json` files under a matter's
 * RFP-Received track and writes the four Tier 2 output files atomically.
 *
 * Files written at the matter root (spec §5):
 *   - tier2-financial-picture.json
 *   - tier2-timeline.json
 *   - tier2-flags.md
 *   - tier2-summary.md
 */

import { promises as fs } from "fs";
import { join, dirname } from "path";
import { randomUUID } from "crypto";
import type { Tier1Extract } from "./tier1-output";
import {
  runAggregation,
  type Tier2AggregationResult,
  type Tier2Matter,
} from "./tier2-aggregator";

export const TIER2_FINANCIAL_FILENAME = "tier2-financial-picture.json";
export const TIER2_TIMELINE_FILENAME = "tier2-timeline.json";
export const TIER2_FLAGS_FILENAME = "tier2-flags.md";
export const TIER2_SUMMARY_FILENAME = "tier2-summary.md";

export interface Tier2OutputPaths {
  financialPicturePath: string;
  timelinePath: string;
  flagsPath: string;
  summaryPath: string;
}

/**
 * Read every `tier1-extract.json` under `<matterRoot>/RFP-Received/<dir>/processed/`.
 * Unreadable / malformed files are skipped with a console warning rather
 * than aborting the aggregation; gap detection already surfaces requests
 * with no usable data.
 */
export async function readAllRfpReceivedTier1Extracts(
  matterRoot: string,
): Promise<Tier1Extract[]> {
  const receivedRoot = join(matterRoot, "RFP-Received");
  let requestDirs: string[] = [];
  try {
    const entries = await fs.readdir(receivedRoot, { withFileTypes: true });
    requestDirs = entries.filter((e) => e.isDirectory()).map((e) => e.name);
  } catch (err) {
    if ((err as NodeJS.ErrnoException).code === "ENOENT") return [];
    throw err;
  }

  const extracts: Tier1Extract[] = [];
  for (const dir of requestDirs.sort()) {
    const extractPath = join(receivedRoot, dir, "processed", "tier1-extract.json");
    try {
      const raw = await fs.readFile(extractPath, "utf-8");
      const parsed = JSON.parse(raw) as Tier1Extract;
      if (
        parsed &&
        typeof parsed === "object" &&
        typeof parsed.request_id === "string" &&
        Array.isArray(parsed.files)
      ) {
        extracts.push(parsed);
      } else {
        console.warn(`[tier2-output] skipping malformed tier1-extract.json at ${extractPath}`);
      }
    } catch (err) {
      if ((err as NodeJS.ErrnoException).code !== "ENOENT") {
        console.warn(
          `[tier2-output] could not read ${extractPath}: ${(err as Error).message}`,
        );
      }
    }
  }
  return extracts;
}

async function writeAtomic(targetPath: string, content: string): Promise<void> {
  const tmp = join(
    dirname(targetPath),
    `.${targetPath.split("/").pop()}.tmp.${randomUUID()}`,
  );
  await fs.mkdir(dirname(targetPath), { recursive: true });
  await fs.writeFile(tmp, content, "utf-8");
  await fs.rename(tmp, targetPath);
}

export interface WriteTier2OutputArgs {
  matterRoot: string;
  result: Tier2AggregationResult;
}

export async function writeTier2Output(args: WriteTier2OutputArgs): Promise<Tier2OutputPaths> {
  const financialPicturePath = join(args.matterRoot, TIER2_FINANCIAL_FILENAME);
  const timelinePath = join(args.matterRoot, TIER2_TIMELINE_FILENAME);
  const flagsPath = join(args.matterRoot, TIER2_FLAGS_FILENAME);
  const summaryPath = join(args.matterRoot, TIER2_SUMMARY_FILENAME);

  await writeAtomic(financialPicturePath, JSON.stringify(args.result.financialPicture, null, 2));
  await writeAtomic(timelinePath, JSON.stringify(args.result.timeline, null, 2));
  await writeAtomic(flagsPath, args.result.flagsMarkdown);
  await writeAtomic(summaryPath, args.result.summaryMarkdown);

  return { financialPicturePath, timelinePath, flagsPath, summaryPath };
}

export interface AggregateAndWriteArgs {
  matterRoot: string;
  matter: Tier2Matter;
  nowIso?: () => string;
}

export interface AggregateAndWriteResult {
  paths: Tier2OutputPaths;
  extractCount: number;
  eventCount: number;
  gapCount: number;
}

/**
 * High-level entry point: read all RFP-Received tier1 extracts → aggregate →
 * write the four output files. Used by the pipeline wrapper in C2.
 */
export async function aggregateAndWriteTier2(
  args: AggregateAndWriteArgs,
): Promise<AggregateAndWriteResult> {
  const tier1Extracts = await readAllRfpReceivedTier1Extracts(args.matterRoot);
  const result = runAggregation({
    matter: args.matter,
    tier1Extracts,
    nowIso: args.nowIso,
  });
  const paths = await writeTier2Output({ matterRoot: args.matterRoot, result });
  return {
    paths,
    extractCount: tier1Extracts.length,
    eventCount: result.timeline.events.length,
    gapCount: result.financialPicture.gaps.length,
  };
}
