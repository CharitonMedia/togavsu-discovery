import { NextRequest, NextResponse } from "next/server";
import { requireDiscoveryApi } from "@/lib/discovery/api-auth";
import { exportAndFileResponse, ExportError } from "@/lib/discovery/export-response";
import { isClientPosition } from "@/config/client-positions";

/**
 * POST /api/matters/[id]/discovery/[setId]/export[?supplemental=1]
 * Build the response DOCX (or Supplemental Answers with ?supplemental=1) and
 * file it on the matter's documents. Attorney or agent only (attorney signs).
 *
 * Body (all optional): { clientPosition, opposingParty, caseNumber, county }.
 * clientPosition is used only when matters.client_position is NULL; without
 * either, 400 { error: "client_position_required" }.
 *
 * 200 { documentId, displayName, editUrl }
 */
export async function POST(
  request: NextRequest,
  { params }: { params: Promise<{ id: string; setId: string }> },
) {
  const gate = await requireDiscoveryApi();
  if ("response" in gate) return gate.response;
  if (gate.role !== "attorney") {
    return NextResponse.json({ error: "Only attorneys can export response documents" }, { status: 403 });
  }

  const { id: matterId, setId } = await params;
  const body = (await request.json().catch(() => ({}))) as Record<string, unknown>;
  const str = (v: unknown) => (typeof v === "string" && v.trim() ? v.trim() : null);
  const clientPosition = str(body.clientPosition);
  if (clientPosition && !isClientPosition(clientPosition)) {
    return NextResponse.json({ error: "clientPosition must be plaintiff, defendant, petitioner or respondent" }, { status: 400 });
  }
  const supplemental = ["1", "true"].includes(request.nextUrl.searchParams.get("supplemental") ?? "");

  try {
    const { documentId, displayName } = await exportAndFileResponse({
      setId,
      matterId,
      mode: supplemental ? "supplemental" : "response",
      overrides: {
        clientPosition,
        opposingParty: str(body.opposingParty),
        caseNumber: str(body.caseNumber),
        county: str(body.county),
      },
      staffId: gate.staff?.id ?? null,
    });
    return NextResponse.json({ documentId, displayName, editUrl: `/documents/${documentId}/edit` });
  } catch (err) {
    if (err instanceof ExportError) {
      return NextResponse.json({ error: err.code, message: err.message }, { status: err.status });
    }
    console.error("Discovery export error:", err);
    return NextResponse.json({ error: err instanceof Error ? err.message : "Export failed" }, { status: 500 });
  }
}
