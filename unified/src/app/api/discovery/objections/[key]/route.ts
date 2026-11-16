import { NextRequest, NextResponse } from "next/server";
import { eq } from "drizzle-orm";
import { db } from "@/lib/db";
import { discoveryObjections } from "@/db/schema/discovery";
import { requireAdminOrAgentApi } from "@/lib/discovery/api-auth";

export async function PATCH(req: NextRequest, { params }: { params: Promise<{ key: string }> }) {
  const gate = await requireAdminOrAgentApi();
  if ("response" in gate) return gate.response;
  const { key } = await params;
  const b = await req.json().catch(() => null);
  if (!b || typeof b !== "object") return NextResponse.json({ error: "invalid body" }, { status: 400 });
  const set: Partial<typeof discoveryObjections.$inferInsert> = { updatedAt: new Date() };
  if (b.label !== undefined) {
    if (typeof b.label !== "string" || !b.label.trim()) return NextResponse.json({ error: "label must be non-empty" }, { status: 400 });
    set.label = b.label.trim();
  }
  if (b.text !== undefined) {
    if (typeof b.text !== "string" || !b.text.trim()) return NextResponse.json({ error: "text must be non-empty" }, { status: 400 });
    set.text = b.text.trim();
  }
  if (b.sort !== undefined) {
    if (!Number.isInteger(b.sort)) return NextResponse.json({ error: "sort must be an integer" }, { status: 400 });
    set.sort = b.sort;
  }
  if (b.active !== undefined) {
    if (typeof b.active !== "boolean") return NextResponse.json({ error: "active must be boolean" }, { status: 400 });
    set.active = b.active;
  }
  const [row] = await db.update(discoveryObjections).set(set).where(eq(discoveryObjections.key, key)).returning();
  if (!row) return NextResponse.json({ error: "not found" }, { status: 404 });
  return NextResponse.json({ key: row.key, label: row.label, text: row.text, active: row.active, sort: row.sort });
}
