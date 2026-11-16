import { asc, eq } from "drizzle-orm";
import { db } from "@/lib/db";
import { discoveryObjections } from "@/db/schema/discovery";

export async function listObjections({ activeOnly = true }: { activeOnly?: boolean } = {}) {
  const q = db.select().from(discoveryObjections);
  const rows = await (activeOnly ? q.where(eq(discoveryObjections.active, true)) : q).orderBy(
    asc(discoveryObjections.sort),
    asc(discoveryObjections.key),
  );
  return rows.map((r) => ({ key: r.key, label: r.label, text: r.text, active: r.active, sort: r.sort }));
}

export function renderObjectionText(
  text: string,
  { party, requestNoun }: { party: string; requestNoun: string },
): string {
  return text.replaceAll("{{party}}", party).replaceAll("{{request_noun}}", requestNoun);
}

// Ordered: first matching pattern wins per token.
const GROUND_PATTERNS: [RegExp, string][] = [
  [/overbroad|over-broad/, "overbroad"],
  [/vague|ambiguous/, "vague"],
  [/compound/, "compound"],
  [/privilege/, "privileged"],
  [/relevan/, "relevance"],
  [/burden/, "burdensome"],
  [/assum/, "assumes_facts"],
  [/legal[ _-]*conclusion/, "legal_conclusion"],
];

export function normalizeGrounds(raw: string | null): string[] {
  if (!raw) return [];
  const out: string[] = [];
  for (const tok of raw.toLowerCase().split(/[,;]/)) {
    const hit = GROUND_PATTERNS.find(([re]) => re.test(tok));
    if (hit && !out.includes(hit[1])) out.push(hit[1]);
  }
  return out;
}
