import { NextRequest, NextResponse } from "next/server";
import { requireDiscoveryApi } from "@/lib/discovery/api-auth";
import { db } from "@/lib/db";
import { discoveryEntities, discoverySets, matters } from "@/lib/schema";
import { getMatterClient } from "@/lib/discovery/matter-client";
import { eq } from "drizzle-orm";
import { sendEmail } from "@/lib/email";
import { getRecipients } from "@/lib/discovery/get-recipients";
import { getFirmSettings } from "@/lib/firm-settings";

async function getMatterName(matterId: string): Promise<string> {
  const client = await getMatterClient(matterId);
  return client?.fullName || "Unknown Matter";
}

interface Entity {
  entityName: string;
  entityType: string | null;
  context: string | null;
  contactInfo: Record<string, unknown> | null;
  mentionCount: number | null;
  flags: unknown;
}

export async function POST(
  _request: NextRequest,
  { params }: { params: Promise<{ id: string; setId: string }> },
) {
  const gate = await requireDiscoveryApi();
  if ("response" in gate) return gate.response;
  const role = gate.role;

  const { id: matterId, setId } = await params;
  const firm = await getFirmSettings();

  const [set] = await db.select().from(discoverySets).where(eq(discoverySets.id, setId));
  if (!set || set.matterId !== matterId) {
    return NextResponse.json({ error: "Discovery set not found" }, { status: 404 });
  }

  const entities = await db
    .select()
    .from(discoveryEntities)
    .where(eq(discoveryEntities.discoverySetId, setId));

  if (entities.length === 0) {
    return NextResponse.json({ error: "No entities found" }, { status: 400 });
  }

  const matterName = await getMatterName(matterId);
  const recipients = await getRecipients(matterId);

  // Group entities with proper typing
  const groups: Record<string, Entity[]> = {};
  for (const e of entities) {
    const g = e.entityType || "other";
    if (!groups[g]) groups[g] = [];
    groups[g].push({
      entityName: e.entityName,
      entityType: e.entityType,
      context: e.context,
      contactInfo: e.contactInfo as Record<string, unknown> | null,
      mentionCount: e.mentionCount,
      flags: e.flags,
    });
  }

  const labels: Record<string, string> = {
    person: "PEOPLE",
    organization: "ORGANIZATIONS",
    address: "ADDRESSES",
    account: "ACCOUNTS",
    other: "OTHER",
  };

  const lines: string[] = [];
  lines.push(`Named Entities from Discovery — ${set.documentTitle || set.sourceFilename}`);
  lines.push(`Matter: ${matterName}\n`);

  for (const group of ["person", "organization", "address", "account", "other"]) {
    if (!groups[group]?.length) continue;
    lines.push(`${labels[group] || group.toUpperCase()} (${groups[group].length})`);
    lines.push("─".repeat(40));
    for (const e of groups[group]) {
      lines.push(`  • ${e.entityName}${e.mentionCount && e.mentionCount > 1 ? ` (${e.mentionCount} mentions)` : ""}`);
      if (e.context) lines.push(`    Context: ${e.context}`);
      if (e.contactInfo && Object.keys(e.contactInfo).length) {
        const info = Object.entries(e.contactInfo).filter(([, v]) => v).map(([k, v]) => `${k}: ${v}`).join(" | ");
        if (info) lines.push(`    Contact: ${info}`);
      }
      if (e.flags) {
        const flagArr = Array.isArray(e.flags) ? e.flags : [];
        if (flagArr.length) lines.push(`    Flags: ${flagArr.join(", ")}`);
      }
    }
    lines.push("");
  }

  lines.push("─".repeat(40));
  lines.push("TASKING");
  lines.push("─".repeat(40));
  lines.push("Please generate a contact plan and/or deposition schedule based on the named entities above. Prioritize individuals mentioned in flags or with incomplete contact information.\n");

  const baseUrl = process.env.BETTER_AUTH_URL || "https://staff.nemolegal.com";
  lines.push(`View analysis: ${baseUrl}/matters/${matterId}/discovery/${setId}`);
  lines.push(`\n— ${firm.firmShortName} Portal`);

  const emailBody = lines.join("\n");
  const subject = `${matterName} — Named Entities from Discovery — Contact Plan Needed`;

  const errors: string[] = [];
  for (const to of recipients) {
    try {
      await sendEmail({ to, subject, text: emailBody });
    } catch (err) {
      console.error(`[EMAIL-ENTITIES] Failed to email ${to}:`, err);
      errors.push(to);
    }
  }

  if (errors.length === recipients.length) {
    return NextResponse.json({ error: "All emails failed to send" }, { status: 500 });
  }

  return NextResponse.json({
    success: true,
    sentTo: recipients.filter((r) => !errors.includes(r)),
    entityCount: entities.length,
  });
}
