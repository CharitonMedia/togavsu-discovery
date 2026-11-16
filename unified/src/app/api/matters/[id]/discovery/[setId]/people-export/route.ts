import { NextRequest, NextResponse } from "next/server";
import { requireDiscoveryApi } from "@/lib/discovery/api-auth";
import { exportPeople, OutputError } from "@/lib/discovery/opposing-outputs";

/**
 * POST /api/matters/[id]/discovery/[setId]/people-export
 * The people named in the answers, for interview scheduling: a CSV and a PDF,
 * both filed to the matter.
 */
export async function POST(
  _request: NextRequest,
  { params }: { params: Promise<{ id: string; setId: string }> },
) {
  const gate = await requireDiscoveryApi();
  if ("response" in gate) return gate.response;
  const { id: matterId, setId } = await params;
  try {
    return NextResponse.json({ success: true, ...(await exportPeople(matterId, setId, gate.staff?.id ?? null)) });
  } catch (err) {
    if (err instanceof OutputError) return NextResponse.json({ error: err.message }, { status: err.status });
    console.error("[PEOPLE-EXPORT] failed:", err);
    return NextResponse.json({ error: err instanceof Error ? err.message : "Export failed" }, { status: 500 });
  }
}
