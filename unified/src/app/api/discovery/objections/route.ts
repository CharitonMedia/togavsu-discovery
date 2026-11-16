import { NextRequest, NextResponse } from "next/server";
import { db } from "@/lib/db";
import { discoveryObjections } from "@/db/schema/discovery";
import { requireDiscoveryApi, requireAdminOrAgentApi } from "@/lib/discovery/api-auth";
import { listObjections } from "@/lib/discovery/objections";

const KEY_RE = /^[a-z][a-z0-9_]{1,49}$/;

export async function GET(req: NextRequest) {
  const gate = await requireDiscoveryApi();
  if ("response" in gate) return gate.response;
  const all = req.nextUrl.searchParams.get("all") === "1";
  return NextResponse.json(await listObjections({ activeOnly: !all }));
}

export async function POST(req: NextRequest) {
  const gate = await requireAdminOrAgentApi();
  if ("response" in gate) return gate.response;
  const b = await req.json().catch(() => null);
  const key = typeof b?.key === "string" ? b.key : "";
  const label = typeof b?.label === "string" ? b.label.trim() : "";
  const text = typeof b?.text === "string" ? b.text.trim() : "";
  if (!KEY_RE.test(key)) return NextResponse.json({ error: "key must match ^[a-z][a-z0-9_]{1,49}$" }, { status: 400 });
  if (!label || !text) return NextResponse.json({ error: "label and text required" }, { status: 400 });
  const sort = Number.isInteger(b.sort) ? b.sort : 0;
  const [row] = await db
    .insert(discoveryObjections)
    .values({ key, label, text, sort })
    .onConflictDoNothing()
    .returning();
  if (!row) return NextResponse.json({ error: "key already exists" }, { status: 409 });
  return NextResponse.json({ key: row.key, label: row.label, text: row.text, active: row.active, sort: row.sort }, { status: 201 });
}
