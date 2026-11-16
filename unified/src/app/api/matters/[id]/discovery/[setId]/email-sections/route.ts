import { NextRequest, NextResponse } from "next/server";
import { requireDiscoveryApi } from "@/lib/discovery/api-auth";
import { db } from "@/lib/db";
import { discoverySets, discoveryEntities, matters } from "@/lib/schema";
import { getMatterClient } from "@/lib/discovery/matter-client";
import { eq } from "drizzle-orm";
import { sendEmail } from "@/lib/email";
import { getRecipients } from "@/lib/discovery/get-recipients";
import { getFirmSettings } from "@/lib/firm-settings";

async function getMatterName(matterId: string): Promise<string> {
  const client = await getMatterClient(matterId);
  return client?.fullName || "Unknown Matter";
}

interface AnalysisData {
  disclosures: Array<{ question_number: string; summary: string; completeness: string }>;
  objections: Array<{ question_number: string; grounds: string; text: string }>;
  flags: Array<{ type: string; description: string; related_questions: string[] }>;
  overall_assessment: string;
}

interface Entity {
  entityName: string;
  entityType: string | null;
  context: string | null;
  contactInfo: Record<string, unknown> | null;
  mentionCount: number | null;
}

function formatAssessment(assessment: string): string {
  return `OVERALL ASSESSMENT\n${"─".repeat(40)}\n${assessment}\n`;
}

function formatDisclosures(disclosures: AnalysisData["disclosures"]): string {
  if (!disclosures.length) return "";
  let out = `DISCLOSURE INVENTORY (${disclosures.length})\n${"─".repeat(40)}\n`;
  for (const d of disclosures) {
    out += `  #${d.question_number} [${d.completeness.toUpperCase()}] — ${d.summary}\n`;
  }
  return out;
}

function formatObjections(objections: AnalysisData["objections"]): string {
  if (!objections.length) return "";
  let out = `OBJECTION INVENTORY (${objections.length})\n${"─".repeat(40)}\n`;
  for (const o of objections) {
    out += `  #${o.question_number} [${o.grounds}] — ${o.text}\n`;
  }
  return out;
}

function formatFlags(flags: AnalysisData["flags"]): string {
  if (!flags.length) return "";
  let out = `FLAGS (${flags.length})\n${"─".repeat(40)}\n`;
  for (const f of flags) {
    const qs = f.related_questions.length ? ` (Questions: ${f.related_questions.join(", ")})` : "";
    out += `  [${f.type.toUpperCase()}]${qs}\n  ${f.description}\n\n`;
  }
  return out;
}

function formatEntities(entities: Entity[]): string {
  if (!entities.length) return "";
  const groups: Record<string, Entity[]> = {};
  for (const e of entities) {
    const g = e.entityType || "other";
    if (!groups[g]) groups[g] = [];
    groups[g].push(e);
  }

  const labels: Record<string, string> = { person: "People", organization: "Organizations", address: "Addresses", account: "Accounts", other: "Other" };
  let out = `NAMED ENTITIES (${entities.length})\n${"─".repeat(40)}\n`;
  for (const group of ["person", "organization", "address", "account", "other"]) {
    if (!groups[group]?.length) continue;
    out += `\n  ${labels[group] || group}\n`;
    for (const e of groups[group]) {
      out += `    • ${e.entityName}`;
      if (e.mentionCount && e.mentionCount > 1) out += ` (${e.mentionCount}x)`;
      out += "\n";
      if (e.context) out += `      ${e.context}\n`;
      if (e.contactInfo && Object.keys(e.contactInfo).length) {
        const info = Object.entries(e.contactInfo).filter(([, v]) => v).map(([k, v]) => `${k}: ${v}`).join(" | ");
        if (info) out += `      Contact: ${info}\n`;
      }
    }
  }
  return out;
}

export async function POST(
  request: NextRequest,
  { params }: { params: Promise<{ id: string; setId: string }> },
) {
  const gate = await requireDiscoveryApi();
  if ("response" in gate) return gate.response;
  const role = gate.role;

  const { id: matterId, setId } = await params;
  const firm = await getFirmSettings();

  const body = await request.json();
  const sections: string[] = body.sections;
  if (!Array.isArray(sections) || sections.length === 0) {
    return NextResponse.json({ error: "No sections selected" }, { status: 400 });
  }

  const [set] = await db.select().from(discoverySets).where(eq(discoverySets.id, setId));
  if (!set || set.matterId !== matterId) {
    return NextResponse.json({ error: "Discovery set not found" }, { status: 404 });
  }

  const analysis = set.analysis as AnalysisData | null;
  if (!analysis) {
    return NextResponse.json({ error: "No analysis available" }, { status: 400 });
  }

  const matterName = await getMatterName(matterId);
  const recipients = await getRecipients(matterId);

  const parts: string[] = [];
  parts.push(`Discovery Analysis Selections — ${set.documentTitle || set.sourceFilename}`);
  parts.push(`Matter: ${matterName}\n`);

  if (sections.includes("overall_assessment")) {
    parts.push(formatAssessment(analysis.overall_assessment));
  }
  if (sections.includes("disclosures")) {
    parts.push(formatDisclosures(analysis.disclosures));
  }
  if (sections.includes("objections")) {
    parts.push(formatObjections(analysis.objections));
  }
  if (sections.includes("flags")) {
    parts.push(formatFlags(analysis.flags));
  }
  if (sections.includes("entities")) {
    const ents = await db
      .select()
      .from(discoveryEntities)
      .where(eq(discoveryEntities.discoverySetId, setId));
    parts.push(formatEntities(ents.map((e) => ({
      entityName: e.entityName,
      entityType: e.entityType,
      context: e.context,
      contactInfo: e.contactInfo as Record<string, unknown> | null,
      mentionCount: e.mentionCount,
    }))));
  }

  const baseUrl = process.env.BETTER_AUTH_URL || "https://staff.nemolegal.com";
  parts.push(`\nView full analysis: ${baseUrl}/matters/${matterId}/discovery/${setId}`);
  parts.push(`\n— ${firm.firmShortName} Portal`);

  const emailBody = parts.filter(Boolean).join("\n");
  const subject = `${matterName} — Discovery Analysis Selections`;

  const errors: string[] = [];
  for (const to of recipients) {
    try {
      await sendEmail({ to, subject, text: emailBody });
    } catch (err) {
      console.error(`[EMAIL-SECTIONS] Failed to email ${to}:`, err);
      errors.push(to);
    }
  }

  if (errors.length === recipients.length) {
    return NextResponse.json({ error: "All emails failed to send" }, { status: 500 });
  }

  return NextResponse.json({
    success: true,
    sentTo: recipients.filter((r) => !errors.includes(r)),
    sectionCount: sections.length,
  });
}
