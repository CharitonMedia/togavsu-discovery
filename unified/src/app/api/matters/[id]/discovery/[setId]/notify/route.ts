import { buildClientDiscoveryUrl } from "@/lib/discovery/client-link";
import { requireDiscoveryApi } from "@/lib/discovery/api-auth";
import { NextRequest, NextResponse } from "next/server";
import { db } from "@/lib/db";
import { discoverySets, matters } from "@/lib/schema";
import { getMatterClient } from "@/lib/discovery/matter-client";
import { eq } from "drizzle-orm";
import { sendEmail } from "@/lib/email";

/**
 * POST /api/matters/[id]/discovery/[setId]/notify
 * "Share to client portal" action. First share needs status staff_review AND
 * approved_for_client_at (409 otherwise); resend allowed from sent_to_client /
 * in_progress. Transitions to sent_to_client and emails the client.
 * Staff/attorney auth required.
 */
export async function POST(
  _request: NextRequest,
  { params }: { params: Promise<{ id: string; setId: string }> },
) {
  const gate = await requireDiscoveryApi();
  if ("response" in gate) return gate.response;
  const role = gate.role;

  const { id: matterId, setId } = await params;

  // Verify matter exists and get client info
  const [matter] = await db
    .select({ id: matters.id })
    .from(matters)
    .where(eq(matters.id, matterId));

  if (!matter) {
    return NextResponse.json({ error: "Matter not found" }, { status: 404 });
  }

  // Get the discovery set
  const [set] = await db
    .select()
    .from(discoverySets)
    .where(eq(discoverySets.id, setId));

  if (!set || set.matterId !== matterId) {
    return NextResponse.json({ error: "Discovery set not found" }, { status: 404 });
  }

  // Validate status allows sending/resending
  const sendableStatuses = ["staff_review", "sent_to_client", "in_progress"];
  if (!sendableStatuses.includes(set.status)) {
    return NextResponse.json(
      { error: `Cannot send to client: status is "${set.status}"` },
      { status: 400 },
    );
  }

  const isResend = set.status !== "staff_review";

  // First share needs "Approved for client" (PRD-rogs-rfp 5.3). Resends are already past review.
  if (!isResend && !set.approvedForClientAt) {
    return NextResponse.json(
      { error: "Approve for client first: a staff member must click \"Approved for client\" before sharing to the client portal" },
      { status: 409 },
    );
  }

  // Get client email (v3: contact with role "client" on the matter)
  const client = await getMatterClient(matter.id);

  if (!client || !client.email) {
    return NextResponse.json({ error: "Client (or client email) not found" }, { status: 404 });
  }

  const now = new Date();

  // Update discovery set status
  await db
    .update(discoverySets)
    .set({
      status: "sent_to_client",
      ...(isResend ? {} : { staffReviewedAt: now, staffReviewedBy: gate.staff?.authUserId ?? null }),
      clientNotifiedAt: now,
      updatedAt: now,
    })
    .where(eq(discoverySets.id, setId));

  // Build email
  // Client-facing link: the v3 client portal (discovery client UI ships in Phase 2 / P1-3).
  const discoveryUrl = buildClientDiscoveryUrl(setId);
  const docTitle = set.documentTitle || set.sourceFilename;

  const subject = "Action Required — Discovery Questions from Nolan Law Firm";

  const text = `Dear ${client.fullName},

Your attorney has shared discovery questions that require your response.

Document: ${docTitle}
${set.responseDeadline ? `Response Deadline: ${set.responseDeadline}` : ""}

Please log in to your client portal to review and answer the questions:
${discoveryUrl}

If you have any questions, please contact our office.

Nolan Law Firm`;

  const html = `
<div style="font-family: 'Inter', -apple-system, BlinkMacSystemFont, sans-serif; max-width: 600px; margin: 0 auto; padding: 20px;">
  <div style="border-bottom: 2px solid #C47A4F; padding-bottom: 16px; margin-bottom: 24px;">
    <h1 style="font-family: 'Georgia', serif; font-size: 22px; color: #2C2822; margin: 0;">
      Nolan <span style="color: #C47A4F;">Law Firm</span>
    </h1>
  </div>

  <p style="color: #4A453B; font-size: 15px; line-height: 1.6;">Dear ${client.fullName},</p>

  <p style="color: #4A453B; font-size: 15px; line-height: 1.6;">
    Your attorney has shared discovery questions that require your response.
  </p>

  <div style="background-color: #FAF8F5; border: 1px solid #DDD8CE; border-radius: 8px; padding: 16px; margin: 20px 0;">
    <p style="margin: 0 0 8px 0; color: #7A7365; font-size: 13px;">Document</p>
    <p style="margin: 0 0 12px 0; color: #2C2822; font-weight: 500;">${docTitle}</p>
    ${set.responseDeadline ? `
    <p style="margin: 0 0 8px 0; color: #7A7365; font-size: 13px;">Response Deadline</p>
    <p style="margin: 0; color: #9B5530; font-weight: 500;">${set.responseDeadline}</p>
    ` : ""}
  </div>

  <div style="text-align: center; margin: 28px 0;">
    <a href="${discoveryUrl}" style="display: inline-block; background-color: #C47A4F; color: white; text-decoration: none; padding: 12px 32px; border-radius: 6px; font-weight: 500; font-size: 15px;">
      Review &amp; Answer Questions
    </a>
  </div>

  <p style="color: #7A7365; font-size: 13px; line-height: 1.6;">
    If you have any questions, please contact our office.
  </p>

  <div style="border-top: 1px solid #DDD8CE; margin-top: 32px; padding-top: 16px;">
    <p style="color: #B5AE9F; font-size: 12px; margin: 0;">Nolan Law Firm</p>
  </div>
</div>`;

  try {
    await sendEmail({
      to: client.email,
      subject,
      text,
      html,
    });
  } catch (emailErr) {
    console.error("[DISCOVERY] Failed to send notification email:", emailErr);
    // Don't fail the request — status already updated
  }

  return NextResponse.json({
    success: true,
    status: "sent_to_client",
    clientEmail: client.email,
  });
}
