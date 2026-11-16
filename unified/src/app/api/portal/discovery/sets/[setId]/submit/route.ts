import { NextRequest, NextResponse } from "next/server";
import { eq } from "drizzle-orm";
import { db } from "@/db";
import { discoveryQuestions, discoverySets } from "@/db/schema";
import { getAuthedClient } from "@/lib/discovery/rfp-portal-auth";
import {
  CLIENT_EDITABLE_STATUSES,
  loadDiscoverySetForClient,
} from "@/lib/discovery/set-portal-auth";
import { getFirmSettings } from "@/lib/firm-settings";
import { clientAndMatter, emailStaff, staffSetUrl } from "@/lib/discovery/notify-staff";

/**
 * POST /api/portal/discovery/sets/[setId]/submit
 * Submit final answers: questions -> submitted, set -> submitted (back to
 * staff review per P1-3), staff notified. Validation warnings never block
 * submission.
 */
export async function POST(
  _request: NextRequest,
  { params }: { params: Promise<{ setId: string }> },
) {
  const authed = await getAuthedClient();
  if (!authed.ok) {
    return NextResponse.json(
      { error: authed.status === 401 ? "Unauthorized" : "Forbidden" },
      { status: authed.status },
    );
  }

  const { setId } = await params;
  const firm = await getFirmSettings();
  const set = await loadDiscoverySetForClient(authed.ctx.contactId, setId);
  if (!set) return NextResponse.json({ error: "Not found" }, { status: 404 });

  if (!CLIENT_EDITABLE_STATUSES.includes(set.status)) {
    return NextResponse.json(
      { error: "This questionnaire cannot be submitted" },
      { status: 400 },
    );
  }

  await db
    .update(discoveryQuestions)
    .set({ answerState: "submitted", updatedAt: new Date() })
    .where(eq(discoveryQuestions.discoverySetId, setId));

  await db
    .update(discoverySets)
    .set({ status: "submitted", clientSubmittedAt: new Date(), updatedAt: new Date() })
    .where(eq(discoverySets.id, setId));

  // Staff notification (PRD stage 3 item 6): subject exactly
  // "[Client] finished discovery answers, [matter number]". The matter now shows
  // "Client completed: review" (lib/discovery/matter-flags.ts).
  const { clientName, matterNumber } = await clientAndMatter(authed.ctx.contactId, set.matterId);
  const docTitle = set.documentTitle || set.sourceFilename;
  await emailStaff(
    set.matterId,
    `${clientName} finished discovery answers, ${matterNumber}`,
    `${clientName} has submitted their discovery answers.\n\nMatter: ${matterNumber}\nDocument: ${docTitle}\n\n` +
      `Review: ${staffSetUrl(set.matterId, setId)}\n\n— ${firm.firmShortName} Portal`,
    "discovery.submit",
  );

  return NextResponse.json({ success: true });
}
