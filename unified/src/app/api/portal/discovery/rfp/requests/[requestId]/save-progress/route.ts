import { NextRequest, NextResponse } from "next/server";
import { and, eq } from "drizzle-orm";
import { db } from "@/db";
import { rfpSessions } from "@/db/schema";
import {
  getAuthedClient,
  getOrCreateSession,
  loadRfpRequestForClient,
} from "@/lib/discovery/rfp-portal-auth";

/**
 * POST /api/portal/discovery/rfp/requests/[requestId]/save-progress
 * Bumps lastActiveAt on the client's session row.
 */
export async function POST(
  _request: NextRequest,
  { params }: { params: Promise<{ requestId: string }> },
) {
  const authed = await getAuthedClient();
  if (!authed.ok) {
    return NextResponse.json(
      { error: authed.status === 401 ? "Unauthorized" : "Forbidden" },
      { status: authed.status },
    );
  }
  const { userId, contactId } = authed.ctx;
  const { requestId } = await params;

  try {
    const loaded = await loadRfpRequestForClient(contactId, requestId);
    if (!loaded) return NextResponse.json({ error: "Not found" }, { status: 404 });
    const { request: rfpReq } = loaded;

    // Ensure a session row exists
    await getOrCreateSession(rfpReq.id, userId);

    const savedAt = new Date();
    await db
      .update(rfpSessions)
      .set({ lastActiveAt: savedAt })
      .where(
        and(
          eq(rfpSessions.rfpRequestId, rfpReq.id),
          eq(rfpSessions.clientUserId, userId),
        ),
      );

    return NextResponse.json({ ok: true, savedAt: savedAt.toISOString() });
  } catch (err) {
    console.error("[rfp save-progress] failed:", err);
    return NextResponse.json({ error: "Internal server error" }, { status: 500 });
  }
}
