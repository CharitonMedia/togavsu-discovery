import { NextRequest, NextResponse } from "next/server";
import { pool } from "@/lib/db";
import { requireDiscoveryApi } from "@/lib/discovery/api-auth";
import { isUuid } from "@/lib/discovery/firm-review";

type Params = { params: Promise<{ id: string; setId: string; supId: string }> };

/**
 * PATCH /api/matters/[id]/discovery/[setId]/supplements/[supId]
 *   { firmNotes?: string|null, firmText?: string|null, reviewed?: true }
 * Staff review of a client supplement (Rule 56.01(e)): notes, the firm's version
 * of the supplemental answer, and "Mark supplement reviewed" (reviewed: true sets
 * reviewed_at/by, which clears the "Client supplement: review" matter flag).
 * The client's text is never changed. Objection and privilege apply at the
 * question level (.../questions/[qid]/...).
 */
export async function PATCH(request: NextRequest, { params }: Params) {
  const gate = await requireDiscoveryApi();
  if ("response" in gate) return gate.response;
  const { id: matterId, setId, supId } = await params;
  if (![matterId, setId, supId].every(isUuid)) {
    return NextResponse.json({ error: "Supplement not found" }, { status: 404 });
  }
  const body = (await request.json().catch(() => null)) as Record<string, unknown> | null;
  if (!body) return NextResponse.json({ error: "JSON body required" }, { status: 400 });

  const sets: string[] = [];
  const vals: unknown[] = [supId, setId, matterId];
  for (const [key, col] of [["firmNotes", "firm_notes"], ["firmText", "firm_text"]] as const) {
    if (!(key in body)) continue;
    const v = body[key];
    if (v !== null && typeof v !== "string") {
      return NextResponse.json({ error: `${key} must be a string or null` }, { status: 400 });
    }
    vals.push(typeof v === "string" && v.trim() ? v : null);
    sets.push(`${col} = $${vals.length}`);
  }
  if (body.reviewed === true) {
    vals.push(gate.actorLabel);
    sets.push(`reviewed_at = COALESCE(s.reviewed_at, now()), reviewed_by = COALESCE(s.reviewed_by, $${vals.length})`);
  }
  if (sets.length === 0) return NextResponse.json({ error: "No fields to update" }, { status: 400 });

  const { rows } = await pool.query(
    `UPDATE discovery_supplements s SET ${sets.join(", ")}
       FROM discovery_sets ds
      WHERE s.id = $1 AND s.discovery_set_id = $2 AND ds.id = s.discovery_set_id AND ds.matter_id = $3
      RETURNING s.id, s.firm_notes, s.firm_text, s.reviewed_by, s.reviewed_at`,
    vals,
  );
  const r = rows[0];
  if (!r) return NextResponse.json({ error: "Supplement not found" }, { status: 404 });
  return NextResponse.json({
    supplement: {
      id: r.id,
      firmNotes: r.firm_notes,
      firmText: r.firm_text,
      reviewedBy: r.reviewed_by,
      reviewedAt: r.reviewed_at?.toISOString() ?? null,
    },
  });
}
