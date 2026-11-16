import { NextRequest, NextResponse } from "next/server";
import {
  getAuthedClient,
  getOrCreateSession,
  loadRfpRequestForClient,
} from "@/lib/discovery/rfp-portal-auth";
import { readManifest } from "@/lib/discovery/rfp-manifest";

/**
 * GET /api/portal/discovery/rfp/requests/[requestId]
 * Full client-facing state for one request:
 *   { request, manifest, session: { inProgressUploads, lastActiveAt } }
 */
export async function GET(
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
    const { request } = loaded;

    // Only served-track requests are accessible to clients.
    if (request.track !== "rfp_served") {
      return NextResponse.json({ error: "Not found" }, { status: 404 });
    }

    let manifest;
    try {
      manifest = await readManifest(request.storagePath);
    } catch (err) {
      console.error(`[rfp/requests/${requestId} GET] manifest read failed:`, err);
      return NextResponse.json(
        { error: "Manifest unavailable. Contact the firm." },
        { status: 500 },
      );
    }

    const session = await getOrCreateSession(request.id, userId);

    return NextResponse.json({
      request: {
        id: request.id,
        requestId: request.requestId,
        track: request.track,
        status: request.status,
        requestText: request.requestText,
        lastUpdated: request.lastUpdated,
      },
      manifest,
      session: {
        inProgressUploads: session.inProgressUploads ?? [],
        lastActiveAt: session.lastActiveAt,
      },
    });
  } catch (err) {
    console.error("[rfp/requests/[id] GET] failed:", err);
    return NextResponse.json({ error: "Internal server error" }, { status: 500 });
  }
}
