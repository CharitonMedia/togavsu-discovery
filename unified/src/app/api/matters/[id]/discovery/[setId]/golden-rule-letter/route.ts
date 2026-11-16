import { NextRequest, NextResponse } from "next/server";
import { requireDiscoveryApi } from "@/lib/discovery/api-auth";
import { draftGoldenRuleLetter, OutputError } from "@/lib/discovery/opposing-outputs";

/**
 * POST /api/matters/[id]/discovery/[setId]/golden-rule-letter
 * Golden Rule letter to opposing counsel listing each unanswered and incomplete
 * answer (inventory + sufficiency; never candor), from
 * templates/golden-rule-letter.docx. Filed to the matter as a DOCX draft.
 * No opposing counsel on the matter: a placeholder line to edit in the editor.
 */
export async function POST(
  _request: NextRequest,
  { params }: { params: Promise<{ id: string; setId: string }> },
) {
  const gate = await requireDiscoveryApi();
  if ("response" in gate) return gate.response;
  const { id: matterId, setId } = await params;
  try {
    const r = await draftGoldenRuleLetter(matterId, setId, gate.staff?.id ?? null);
    return NextResponse.json({ success: true, ...r, editUrl: `/documents/${r.documentId}/edit` });
  } catch (err) {
    if (err instanceof OutputError) return NextResponse.json({ error: err.message }, { status: err.status });
    console.error("[GOLDEN-RULE] Generation failed:", err);
    return NextResponse.json({ error: err instanceof Error ? err.message : "Letter generation failed" }, { status: 500 });
  }
}
