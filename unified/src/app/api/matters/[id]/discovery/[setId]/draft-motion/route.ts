import { NextRequest, NextResponse } from "next/server";
import { requireDiscoveryApi } from "@/lib/discovery/api-auth";
import { sendEmail } from "@/lib/email";
import { getRecipients } from "@/lib/discovery/get-recipients";
import { getFirmSettings } from "@/lib/firm-settings";
import { draftMotion, OutputError } from "@/lib/discovery/opposing-outputs";

/**
 * POST /api/matters/[id]/discovery/[setId]/draft-motion
 * Motion to compel from the set's inventory (objections, one section per
 * objected question) and sufficiency (blank or short answers). Caption,
 * parties, case number and county come from the matter (getCaptionData);
 * missing pieces print as blanks to fill in the DOCX editor. Filed to the
 * matter; emailed to the notify recipients.
 */
export async function POST(
  _request: NextRequest,
  { params }: { params: Promise<{ id: string; setId: string }> },
) {
  const gate = await requireDiscoveryApi();
  if ("response" in gate) return gate.response;
  const { id: matterId, setId } = await params;

  try {
    const r = await draftMotion(matterId, setId, gate.staff?.id ?? null);
    const firm = await getFirmSettings();
    const base = process.env.STAFF_PORTAL_URL || process.env.BETTER_AUTH_URL || "https://staff.nemolegal.com";
    const editUrl = `${base}/documents/${r.documentId}/edit`;
    const recipients = await getRecipients(matterId);
    const text = [
      `A draft Motion to Compel has been filed to the matter for review.`,
      ``,
      `Client: ${r.caption.clientName}`,
      `Case: ${r.caption.caseNumber || "(not on the matter)"}`,
      `County: ${r.caption.county || "(not on the matter)"}`,
      ``,
      `Deficient answers: ${r.deficiencyCount}`,
      `Objections challenged: ${r.objectionCount}`,
      ``,
      `Open in the editor: ${editUrl}`,
      ``,
      `— ${firm.firmShortName} Portal`,
    ].join("\n");
    for (const to of recipients) {
      await sendEmail({
        to,
        subject: `${r.caption.clientName} — DRAFT Motion to Compel — Review Required`,
        text,
        context: "discovery.motion_to_compel",
        attachments: [{ filename: "motion-to-compel-draft.docx", content: r.buffer }],
      }).catch((err) => console.error(`[DRAFT-MOTION] Failed to email ${to}:`, err));
    }
    return NextResponse.json({
      success: true,
      documentId: r.documentId,
      editUrl: `/documents/${r.documentId}/edit`,
      deficiencyCount: r.deficiencyCount,
      objectionCount: r.objectionCount,
      sentTo: recipients,
    });
  } catch (err) {
    if (err instanceof OutputError) return NextResponse.json({ error: err.message }, { status: err.status });
    console.error("[DRAFT-MOTION] Generation failed:", err);
    return NextResponse.json({ error: err instanceof Error ? err.message : "Motion generation failed" }, { status: 500 });
  }
}
