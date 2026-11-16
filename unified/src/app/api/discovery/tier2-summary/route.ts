/**
 * GET /api/discovery/tier2-summary?rfpMatterId=...
 *
 * Returns the NAS contents of `tier2-summary.md` (and, when `file=flags`,
 * `tier2-flags.md`) for a matter whose Tier 2 run is done. Auth:
 * staff | attorney.
 */

import { NextRequest, NextResponse } from "next/server";
import { promises as fs } from "fs";
import { join } from "path";
import { eq } from "drizzle-orm";
import { requireDiscoveryApi } from "@/lib/discovery/api-auth";
import { db } from "@/lib/db";
import { rfpMatters } from "@/lib/schema";
import {
  TIER2_SUMMARY_FILENAME,
  TIER2_FLAGS_FILENAME,
} from "@/lib/discovery/tier2-output";

export async function GET(request: NextRequest) {
  const gate = await requireDiscoveryApi();
  if ("response" in gate) return gate.response;
  const role = gate.role;

  const rfpMatterId = request.nextUrl.searchParams.get("rfpMatterId");
  const fileKind = request.nextUrl.searchParams.get("file") ?? "summary";
  if (!rfpMatterId) {
    return NextResponse.json(
      { error: "rfpMatterId query param is required" },
      { status: 400 },
    );
  }
  if (fileKind !== "summary" && fileKind !== "flags") {
    return NextResponse.json(
      { error: "file must be 'summary' or 'flags'" },
      { status: 400 },
    );
  }

  const matterRows = await db
    .select()
    .from(rfpMatters)
    .where(eq(rfpMatters.id, rfpMatterId))
    .limit(1);
  if (matterRows.length === 0) {
    return NextResponse.json({ error: "Matter not found" }, { status: 404 });
  }
  const m = matterRows[0];
  const filename = fileKind === "flags" ? TIER2_FLAGS_FILENAME : TIER2_SUMMARY_FILENAME;
  const path = join(m.storageRootPath, filename);

  try {
    const content = await fs.readFile(path, "utf-8");
    return NextResponse.json({ path, filename, content });
  } catch (err) {
    if ((err as NodeJS.ErrnoException).code === "ENOENT") {
      return NextResponse.json(
        { error: `${filename} not found; run Tier 2 first`, path },
        { status: 404 },
      );
    }
    return NextResponse.json(
      { error: (err as Error).message || "Internal error" },
      { status: 500 },
    );
  }
}
