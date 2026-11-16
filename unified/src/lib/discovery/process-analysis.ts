/**
 * Answers received (opposing_answers): separate analysis passes
 * (PRD-rogs-rfp-discovery section 9).
 *
 *   split        regex, each question with its answer (no model)
 *   inventory    answered / objected / blank, with objection text
 *   people       every person named -> discovery_entities
 *   sufficiency  did each answer meet the call of the question
 *   consistency  conflicts in stated facts across answers (full Q+A text)
 *   candor       internal, speculative: answers that read as evasive
 *   report       one PDF of all six, filed to the matter
 *
 * Each pass has its own try/catch, its own model setting (purpose
 * discovery.<pass>), its own prompt (prompts/analysis-<pass>.md), and is saved
 * to discovery_sets.analysis as soon as it finishes, so one failure never
 * blocks the others and the set screen shows progress per pass.
 */

import { readFileSync } from "fs";
import { join } from "path";
import { and, eq, ilike, isNull } from "drizzle-orm";
import { db } from "@/lib/db";
import { discoverySets, discoveryEntities, contacts } from "@/lib/schema";
import { callModelJson } from "./model-provider";
import { extractMetadata } from "./extract-metadata";
import { saveAnalysisPdfDocument } from "./analysis-pdf";
import {
  CANDOR_LABEL,
  guardInventory,
  legacyKeys,
  type CandorItem,
  type Conflict,
  type InventoryItem,
  type LegacyFlag,
  type OpposingAnalysis,
  type PassState,
  type PersonContact,
  type SplitItem,
  type SufficiencyItem,
} from "./opposing-analysis";

// --- Split (regex) ---

interface DocumentSection {
  questionNumber: string;
  text: string;
}

/** Lines that end the last answer, or sit between items: signature, verification, certificate, part headings. */
const SECTION_END =
  /\n[ \t]*(?:Respectfully submitted|RESPECTFULLY SUBMITTED|VERIFICATION\b|CERTIFICATE OF SERVICE\b|(?:ANSWERS?|RESPONSES?) TO [A-Z' ]*(?:INTERROGATORIES|REQUESTS))/;

const TYPE_LABEL = (word: string) =>
  /^I/i.test(word) ? "Interrogatory" : /^A/i.test(word) ? "Request for Admission" : "Request for Production";

/**
 * Split discovery response text into individual question/answer sections.
 * Handles common formats: "INTERROGATORY NO. X:", "1.", "REQUEST NO. X", etc.
 * Bare "1." lines count only when the document has no labelled items (else they are
 * general objections or lists inside answers). A document mixing types restarts its
 * numbering per type, so those items are numbered "Request for Production 1" / "Interrogatory 1".
 */
function splitIntoSections(text: string): DocumentSection[] {
  const sectionPattern =
    /(?:^|\n)\s*(?:(?:ANSWER\s+TO\s+)?(INTERROGATOR(?:Y|IES)|REQUEST\s+(?:FOR\s+PRODUCTION\s+)?|ADMISSION\s+)?\s*(?:NO\.?|#|NUMBER)\s*(\d+)[\s.:)\-]|(\d+)\s*[.)]\s+(?=[A-Z]))/gim;

  let matches: Array<{ index: number; type: string; n: string; labelled: boolean }> = [];
  let match: RegExpExecArray | null;
  while ((match = sectionPattern.exec(text)) !== null) {
    matches.push({ index: match.index, type: match[1] ? TYPE_LABEL(match[1]) : "", n: match[2] || match[3], labelled: !!match[2] });
  }
  if (matches.some((m) => m.labelled)) matches = matches.filter((m) => m.labelled);
  if (matches.length === 0) return [{ questionNumber: "1", text }];

  // Same type and number twice: keep the first (likely the question, followed by its answer).
  const seen = new Set<string>();
  const unique = matches.filter((m) => !seen.has(m.type + m.n) && seen.add(m.type + m.n));
  const mixed = new Set(unique.map((m) => m.type)).size > 1;

  return unique.map((m, i) => {
    const section = text.slice(m.index, i + 1 < unique.length ? unique[i + 1].index : text.length);
    const end = SECTION_END.exec(section);
    return {
      questionNumber: mixed && m.type ? `${m.type} ${m.n}` : m.n,
      text: (end ? section.slice(0, end.index) : section).trim(),
    };
  });
}

/** "ANSWER:" / "RESPONSE:" (not "ANSWER TO INTERROGATORY NO. 1"). */
const ANSWER_MARKER = /(?:^|\n)[ \t]*[*_]*[ \t]*(?:ANSWER|RESPONSE)[ \t]*[*_]*[ \t]*[:.\-]/i;

/** Each question with its answer. No marker: the whole section is the question and answer is "". */
export function splitQuestionsAndAnswers(parsedText: string): SplitItem[] {
  return splitIntoSections(parsedText).map((s) => {
    const m = ANSWER_MARKER.exec(s.text);
    if (!m) return { number: s.questionNumber, question: s.text, answer: "", combined: true };
    return {
      number: s.questionNumber,
      question: s.text.slice(0, m.index).trim(),
      answer: s.text.slice(m.index + m[0].length).trim(),
    };
  });
}

// --- Model passes ---

const PROMPT_DIR = join(process.cwd(), "src/lib/discovery/prompts");
const prompt = (pass: string) => readFileSync(join(PROMPT_DIR, `analysis-${pass}.md`), "utf-8");

function contextBlock(definitions: string | null, instructions: string | null): string {
  let s = "";
  if (definitions) s += `<definitions>\n${definitions}\n</definitions>\n\n`;
  if (instructions) s += `<instructions>\n${instructions}\n</instructions>\n\n`;
  return s;
}

function renderItems(items: SplitItem[]): string {
  return items
    .map(
      (i) =>
        `<item number="${i.number}">\n<question>\n${i.question}\n</question>\n<answer>\n${i.combined ? "(no separate answer marker found; any answer is inside the question text)" : i.answer}\n</answer>\n</item>`,
    )
    .join("\n");
}

const str = (v: unknown) => (typeof v === "string" ? v : v == null ? "" : String(v));

function listOf(data: unknown, key: string): Record<string, unknown>[] {
  const v = data && typeof data === "object" ? (data as Record<string, unknown>)[key] : undefined;
  if (!Array.isArray(v)) throw new Error(`model output has no "${key}" list`);
  return v.filter((x): x is Record<string, unknown> => !!x && typeof x === "object");
}

export function parseInventory(data: unknown): InventoryItem[] {
  return listOf(data, "items")
    .filter((d) => str(d.question_number))
    .map((d) => {
      const o = d.objection as Record<string, unknown> | null;
      const objection = o && typeof o === "object" && (o.text || o.grounds) ? { grounds: str(o.grounds), text: str(o.text) } : null;
      const state = ["answered", "objected", "blank"].includes(str(d.state))
        ? (str(d.state) as InventoryItem["state"])
        : objection
          ? "objected"
          : "answered";
      return { question_number: str(d.question_number), state, objection, answer_summary: str(d.answer_summary) };
    });
}

export interface PersonFound {
  name: string;
  question_number: string;
  quote: string;
  who: string;
  relationship: string;
  contact: PersonContact;
  mentions: string[];
}

export function parsePeople(data: unknown): PersonFound[] {
  return listOf(data, "people")
    .filter((d) => str(d.name).trim())
    .map((d) => {
      const c = (d.contact && typeof d.contact === "object" ? d.contact : {}) as Record<string, unknown>;
      const address = c.address && (typeof c.address === "object" || typeof c.address === "string") ? c.address : null;
      return {
        name: str(d.name).trim(),
        question_number: str(d.question_number),
        quote: str(d.quote),
        who: str(d.who),
        relationship: str(d.relationship),
        contact: {
          address: address as PersonContact["address"],
          phone: str(c.phone) || null,
          email: str(c.email) || null,
        },
        mentions: Array.isArray(d.mentions) ? d.mentions.map(str).filter(Boolean) : [],
      };
    });
}

export function parseSufficiency(data: unknown): SufficiencyItem[] {
  const levels = ["complete", "partial", "evasive", "refused"];
  return listOf(data, "items")
    .filter((d) => str(d.question_number))
    .map((d) => {
      const meets = d.meets_call === true;
      const c = str(d.completeness);
      return {
        question_number: str(d.question_number),
        meets_call: meets,
        completeness: (levels.includes(c) ? c : meets ? "complete" : "partial") as SufficiencyItem["completeness"],
        missing: meets ? "" : str(d.missing),
        why: meets ? "" : str(d.why),
      };
    });
}

export function parseConsistency(data: unknown): Conflict[] {
  const side = (v: unknown) => {
    const o = (v && typeof v === "object" ? v : {}) as Record<string, unknown>;
    return { question_number: str(o.question_number), quote: str(o.quote) };
  };
  return listOf(data, "conflicts")
    .map((d) => ({ kind: str(d.kind) || "other", description: str(d.description), a: side(d.a), b: side(d.b) }))
    .filter((c) => c.a.quote && c.b.quote);
}

export function parseCandor(data: unknown): CandorItem[] {
  return listOf(data, "items")
    .filter((d) => str(d.question_number) && str(d.reason))
    .map((d) => ({ question_number: str(d.question_number), quote: str(d.quote), reason: str(d.reason) }));
}

const CHUNK = 15;

/** One call per chunk of items; any chunk failing fails the pass. */
async function callOverItems<T>(
  pass: "inventory" | "people" | "sufficiency" | "consistency" | "candor",
  items: SplitItem[],
  ctx: string,
  parse: (d: unknown) => T[],
  chunk = CHUNK,
): Promise<T[]> {
  const systemPrompt = prompt(pass);
  const out: T[] = [];
  for (let i = 0; i < items.length; i += chunk) {
    const part = items.slice(i, i + chunk);
    out.push(
      ...(await callModelJson(
        {
          systemPrompt,
          userPrompt: ctx + renderItems(part),
          purpose: `discovery.${pass}`,
          // generous: a chunk of long answers, or (consistency) the whole document
          timeoutMs: chunk === CHUNK ? 180_000 : 300_000,
        },
        parse,
      )),
    );
  }
  return out;
}

/** Run one pass; never throws. */
export async function runPass<T extends object>(name: string, fn: () => Promise<T>): Promise<PassState & Partial<T>> {
  try {
    const result = await fn();
    return { ...result, status: "done", finishedAt: new Date().toISOString() };
  } catch (err) {
    const error = err instanceof Error ? err.message : String(err);
    console.warn(`[DISCOVERY] ${name} pass failed: ${error}`);
    return { status: "failed", error: error.slice(0, 500), finishedAt: new Date().toISOString() } as PassState & Partial<T>;
  }
}

// --- People persistence + conflict-style check against firm contacts ---

async function checkAgainstContacts(people: PersonFound[]): Promise<LegacyFlag[]> {
  const flags: LegacyFlag[] = [];
  for (const p of people) {
    const parts = p.name.split(/\s+/);
    if (parts.length < 2) continue;
    const first = parts[0].toLowerCase();
    const last = parts[parts.length - 1];
    const matches = await db
      .select({ firstName: contacts.firstName, lastName: contacts.lastName, kind: contacts.kind })
      .from(contacts)
      .where(ilike(contacts.lastName, last))
      .limit(10);
    const hits = matches.filter((m) => (m.firstName ?? "").toLowerCase().startsWith(first.slice(0, 3)));
    if (hits.length) {
      flags.push({
        type: "conflict_check",
        description: `"${p.name}" from discovery matches existing firm contact(s): ${hits
          .map((m) => `${m.firstName ?? ""} ${m.lastName ?? ""} (${m.kind})`.trim())
          .join("; ")}. Verify no conflict of interest.`,
        related_questions: p.question_number ? [p.question_number] : [],
      });
    }
  }
  return flags;
}

/** Merge duplicates by name; keep rows already added to contacts, replace the rest. */
export function mergePeople(found: PersonFound[]): PersonFound[] {
  const byName = new Map<string, PersonFound>();
  for (const p of found) {
    const key = p.name.toLowerCase().replace(/\s+/g, " ");
    const prev = byName.get(key);
    if (!prev) {
      byName.set(key, { ...p, mentions: [...new Set([p.question_number, ...p.mentions].filter(Boolean))] });
      continue;
    }
    prev.mentions = [...new Set([...prev.mentions, p.question_number, ...p.mentions].filter(Boolean))];
    prev.contact = {
      address: prev.contact.address ?? p.contact.address,
      phone: prev.contact.phone ?? p.contact.phone,
      email: prev.contact.email ?? p.contact.email,
    };
    prev.who ||= p.who;
    prev.relationship ||= p.relationship;
  }
  return [...byName.values()];
}

async function savePeople(setId: string, found: PersonFound[]): Promise<number> {
  const norm = (n: string) => n.toLowerCase().replace(/\s+/g, " ");
  await db
    .delete(discoveryEntities)
    .where(and(eq(discoveryEntities.discoverySetId, setId), isNull(discoveryEntities.contactId)));
  // What is left was added to contacts by staff; never duplicate those.
  const kept = await db
    .select({ entityName: discoveryEntities.entityName })
    .from(discoveryEntities)
    .where(eq(discoveryEntities.discoverySetId, setId));
  const added = new Set(kept.map((r) => norm(r.entityName)));
  const fresh = mergePeople(found).filter((p) => !added.has(norm(p.name)));
  if (fresh.length) {
    await db.insert(discoveryEntities).values(
      fresh.map((p) => ({
        discoverySetId: setId,
        entityName: p.name.slice(0, 500),
        entityType: "person",
        role: p.relationship.slice(0, 30) || null,
        context: p.who || null,
        firstMentionedIn: (p.question_number || p.mentions[0] || "").slice(0, 50) || null,
        mentionCount: Math.max(1, p.mentions.length),
        contactInfo: p.contact,
        flags: { quote: p.quote, mentions: p.mentions },
      })),
    );
  }
  return fresh.length + added.size;
}

// --- Main pipeline ---

export async function processAnalysis(params: {
  discoverySetId: string;
  parsedText: string;
  definitions: string | null;
  instructions: string | null;
}): Promise<{ entityCount: number; flagCount: number; reportDocumentId: string | null }> {
  const { discoverySetId, parsedText, definitions, instructions } = params;

  // Metadata (own purpose discovery.metadata). Not one of the six passes; a failure only leaves the header blank.
  try {
    const metadata = await extractMetadata(parsedText);
    await db
      .update(discoverySets)
      .set({
        documentTitle: metadata.documentTitle,
        discoveryType: metadata.discoveryType,
        servingParty: metadata.servingParty,
        dateServed: metadata.dateServed,
        responseDeadline: metadata.responseDeadline,
        updatedAt: new Date(),
      })
      .where(eq(discoverySets.id, discoverySetId));
  } catch (err) {
    console.warn(`[DISCOVERY] metadata failed: ${err instanceof Error ? err.message : err}`);
  }

  const pending: PassState = { status: "pending" };
  const a: OpposingAnalysis = {
    split: pending,
    inventory: pending,
    people: pending,
    sufficiency: pending,
    consistency: pending,
    candor: { ...pending, label: CANDOR_LABEL },
    report: pending,
  };
  const save = () =>
    db
      .update(discoverySets)
      .set({ analysis: { ...a, ...legacyKeys(a) }, updatedAt: new Date() })
      .where(eq(discoverySets.id, discoverySetId));
  await save();

  a.split = await runPass("split", async () => ({ items: splitQuestionsAndAnswers(parsedText) }));
  await save();
  const items = a.split.items ?? [];
  const answered = items.filter((i) => i.answer.trim() || i.combined);
  const ctx = contextBlock(definitions, instructions);
  console.log(`[DISCOVERY] Split into ${items.length} question/answer items`);

  a.inventory = await runPass("inventory", async () => ({
    items: guardInventory(await callOverItems("inventory", items, ctx, parseInventory), items),
  }));
  await save();

  a.people = await runPass("people", async () => {
    const found = await callOverItems("people", items, ctx, parsePeople);
    const count = await savePeople(discoverySetId, found);
    let conflictFlags: LegacyFlag[] = [];
    try {
      conflictFlags = await checkAgainstContacts(mergePeople(found));
    } catch (err) {
      console.warn(`[DISCOVERY] conflict check failed: ${err}`);
    }
    return { count, conflictFlags };
  });
  await save();

  a.sufficiency = await runPass("sufficiency", async () => ({
    // Blank answers too: an unanswered question is exactly what sufficiency must flag.
    items: await callOverItems("sufficiency", items, ctx, parseSufficiency),
  }));
  await save();

  // Full question + answer text, all at once: conflicts can sit anywhere in the document.
  a.consistency = await runPass("consistency", async () => ({
    items: await callOverItems("consistency", items, ctx, parseConsistency, Math.max(1, items.length)),
  }));
  await save();

  a.candor = {
    ...(await runPass("candor", async () => ({ items: await callOverItems("candor", answered, ctx, parseCandor) }))),
    label: CANDOR_LABEL,
  };
  await save();

  a.report = await runPass("report", async () => {
    const documentId = await saveAnalysisPdfDocument(discoverySetId);
    if (!documentId) throw new Error("set or matter not found");
    return { documentId };
  });
  await db
    .update(discoverySets)
    .set({ analysis: { ...a, ...legacyKeys(a) }, status: "ready", updatedAt: new Date() })
    .where(eq(discoverySets.id, discoverySetId));

  return {
    entityCount: a.people.count ?? 0,
    flagCount: legacyKeys(a).flags.length,
    reportDocumentId: a.report.documentId ?? null,
  };
}
