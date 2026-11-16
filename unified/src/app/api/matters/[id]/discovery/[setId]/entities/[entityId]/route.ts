import { NextRequest, NextResponse } from "next/server";
import { requireDiscoveryApi } from "@/lib/discovery/api-auth";
import { pool } from "@/lib/db";

const UUID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

/**
 * PATCH /api/matters/[id]/discovery/[setId]/entities/[entityId]
 * Body { contactId } marks a person added to contacts (after POST /api/contacts);
 * { contactId: null } clears it.
 */
export async function PATCH(
  request: NextRequest,
  { params }: { params: Promise<{ id: string; setId: string; entityId: string }> },
) {
  const gate = await requireDiscoveryApi();
  if ("response" in gate) return gate.response;
  const { id: matterId, setId, entityId } = await params;

  if (!UUID.test(entityId)) return NextResponse.json({ error: "Entity not found" }, { status: 404 });
  const body = await request.json().catch(() => null);
  const contactId = body?.contactId ?? null;
  if (contactId !== null && (typeof contactId !== "string" || !UUID.test(contactId))) {
    return NextResponse.json({ error: "contactId must be a uuid or null" }, { status: 400 });
  }
  if (contactId) {
    const c = await pool.query("SELECT 1 FROM contacts WHERE id = $1", [contactId]);
    if (c.rowCount === 0) return NextResponse.json({ error: "Contact not found" }, { status: 404 });
  }

  const r = await pool.query(
    `UPDATE discovery_entities e SET contact_id = $1
       FROM discovery_sets s
      WHERE e.id = $2 AND e.discovery_set_id = s.id AND s.id = $3 AND s.matter_id = $4
      RETURNING e.id, e.contact_id`,
    [contactId, entityId, setId, matterId],
  );
  if (r.rowCount === 0) return NextResponse.json({ error: "Entity not found" }, { status: 404 });
  return NextResponse.json({ success: true, entityId: r.rows[0].id, contactId: r.rows[0].contact_id });
}
