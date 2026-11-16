import { NextRequest, NextResponse } from "next/server";
import { promises as fs } from "fs";
import { join } from "path";
import { desc, eq } from "drizzle-orm";
import { requireDiscoveryApi } from "@/lib/discovery/api-auth";
import { db } from "@/lib/db";
import { rfpRequests, rfpTier1Jobs } from "@/lib/schema";
import { readManifest } from "@/lib/discovery/rfp-manifest";

interface FileEntry {
  filename: string;
  size: number;
}

async function listDir(path: string): Promise<FileEntry[]> {
  try {
    const names = await fs.readdir(path);
    const out: FileEntry[] = [];
    for (const name of names) {
      if (name.startsWith(".")) continue;
      try {
        const s = await fs.stat(join(path, name));
        if (s.isFile()) out.push({ filename: name, size: s.size });
      } catch {
        // ignore
      }
    }
    return out.sort((a, b) => a.filename.localeCompare(b.filename));
  } catch (err) {
    if ((err as NodeJS.ErrnoException).code === "ENOENT") return [];
    throw err;
  }
}

/**
 * GET /api/discovery/rfp-received/requests/[requestId]
 * Full state for a received-track request: DB row + manifest + latest tier1 job
 * + file listings for raw/, sorted/, processed/.
 */
export async function GET(
  _request: NextRequest,
  { params }: { params: Promise<{ requestId: string }> },
) {
  const gate = await requireDiscoveryApi();
  if ("response" in gate) return gate.response;
  const role = gate.role;

  const { requestId } = await params;

  const rows = await db
    .select()
    .from(rfpRequests)
    .where(eq(rfpRequests.id, requestId))
    .limit(1);
  if (rows.length === 0) {
    return NextResponse.json({ error: "Request not found" }, { status: 404 });
  }
  const req = rows[0];

  try {
    let manifest: unknown = null;
    try {
      manifest = await readManifest(req.storagePath);
    } catch (err) {
      console.warn(
        `[staff/rfp-received/requests] could not read manifest at ${req.storagePath}: ${(err as Error).message}`,
      );
    }

    const latestJobRows = await db
      .select()
      .from(rfpTier1Jobs)
      .where(eq(rfpTier1Jobs.rfpRequestId, req.id))
      .orderBy(desc(rfpTier1Jobs.triggeredAt))
      .limit(1);
    const latestTier1Job = latestJobRows[0] ?? null;

    const [raw, sorted, processed] = await Promise.all([
      listDir(join(req.storagePath, "raw")),
      listDir(join(req.storagePath, "sorted")),
      listDir(join(req.storagePath, "processed")),
    ]);

    return NextResponse.json({
      request: {
        id: req.id,
        rfpMatterId: req.rfpMatterId,
        requestId: req.requestId,
        track: req.track,
        status: req.status,
        requestText: req.requestText,
        storagePath: req.storagePath,
        activatedAt: req.activatedAt,
        lastUpdated: req.lastUpdated,
      },
      manifest,
      latestTier1Job,
      files: { raw, sorted, processed },
    });
  } catch (err) {
    console.error("[staff/rfp-received/requests] error:", err);
    return NextResponse.json(
      { error: (err as Error).message || "Internal error" },
      { status: 500 },
    );
  }
}
