import { NextRequest, NextResponse } from "next/server";
import { requireDiscoveryApi } from "@/lib/discovery/api-auth";
import {
  provisionMatterIfNeeded,
  provisionRequestIfNeeded,
} from "@/lib/discovery/rfp-provisioning";
import { updatePreamble } from "@/lib/discovery/rfp-matter-index";
import type { RequestKind } from "@/lib/discovery/rfp-types";
import { db } from "@/lib/db";
import { matters } from "@/lib/schema";
import { eq } from "drizzle-orm";

interface RequestInput {
  kind?: RequestKind;
  number?: string;
  suffix?: string | null;
  requestText?: string | null;
}

interface ProvisionBody {
  /** Live v3 matter id (matters.id uuid). Required. */
  matterId?: string;
  clientName?: string;
  caseName?: string;
  requests?: RequestInput[];
  preamble?: string | null;
}

/**
 * POST /api/discovery/rfp-received/provision
 * Provisions (idempotent) an rfp_matter and one or more received-track requests.
 * Applies preamble for rfp_received track if provided.
 */
export async function POST(request: NextRequest) {
  const gate = await requireDiscoveryApi();
  if ("response" in gate) return gate.response;
  const role = gate.role;

  let body: ProvisionBody;
  try {
    body = await request.json();
  } catch {
    return NextResponse.json({ error: "Invalid JSON body" }, { status: 400 });
  }

  const {
    matterId,
    clientName,
    caseName,
    requests,
    preamble,
  } = body;

  const errors: string[] = [];
  if (!matterId || typeof matterId !== "string") {
    errors.push("matterId is required (matters.id uuid)");
  }
  if (!clientName?.trim()) errors.push("clientName is required");
  if (!caseName?.trim()) errors.push("caseName is required");
  if (!Array.isArray(requests) || requests.length === 0) {
    errors.push("requests must be a non-empty array");
  } else {
    for (const r of requests) {
      if (!r.number || typeof r.number !== "string" || !r.number.trim()) {
        errors.push("each request must have a non-empty string 'number'");
        break;
      }
      if (r.kind && r.kind !== "RFP" && r.kind !== "ROG") {
        errors.push("request.kind must be 'RFP' or 'ROG'");
        break;
      }
    }
  }
  if (errors.length > 0) {
    return NextResponse.json({ error: errors.join("; ") }, { status: 400 });
  }

  // Resolve the live matter (identity + canonical folder key)
  const [matter] = await db
    .select({ id: matters.id, internalNumber: matters.internalNumber })
    .from(matters)
    .where(eq(matters.id, matterId!));
  if (!matter) {
    return NextResponse.json({ error: "Matter not found" }, { status: 404 });
  }
  if (!matter.internalNumber) {
    return NextResponse.json(
      { error: "Matter has no internal_number; cannot key its document folder" },
      { status: 400 },
    );
  }

  try {
    const matterResult = await provisionMatterIfNeeded({
      matterId: matter.id,
      internalNumber: matter.internalNumber,
      clientName: clientName!.trim(),
      caseName: caseName!.trim(),
    });

    const createdRequestIds: string[] = [];
    for (const r of requests!) {
      const kind: RequestKind = r.kind ?? "RFP";
      const track = kind === "ROG" ? "rogs_received" : "rfp_received";
      const res = await provisionRequestIfNeeded({
        rfpMatterId: matterResult.rfpMatterId,
        track,
        requestKind: kind,
        requestNumber: r.number!.trim(),
        requestSuffix: r.suffix ?? null,
        requestText: r.requestText ?? null,
      });
      createdRequestIds.push(res.rfpRequestId);
    }

    if (preamble && preamble.trim().length > 0) {
      await updatePreamble(matterResult.storageRootPath, {
        track: "rfp_received",
        text: preamble,
      });
    }

    return NextResponse.json({
      ok: true,
      rfpMatterId: matterResult.rfpMatterId,
      createdRequestIds,
    });
  } catch (err) {
    console.error("[staff/rfp-received/provision] error:", err);
    return NextResponse.json(
      { error: (err as Error).message || "Internal error" },
      { status: 500 },
    );
  }
}
