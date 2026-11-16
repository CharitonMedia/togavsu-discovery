import { readFileSync } from "fs";
import { join } from "path";
import { eq } from "drizzle-orm";
import { db } from "@/lib/db";
import { discoverySets, discoveryQuestions } from "@/lib/schema";
import { callModelJson } from "./model-provider";
import { extractMetadata } from "./extract-metadata";
import { normalizeGrounds } from "./objections";

const QUESTIONS_PROMPT_PATH = join(
  process.cwd(),
  "src/lib/discovery/prompts/extract-questions.md",
);

export interface RawQuestion {
  question_number: string;
  original_text: string;
  simplified_text: string | null;
  question_type: string | null;
  is_objectionable: boolean;
  objection_grounds: string | null;
  sub_parts: Array<{ part_label: string; text: string }> | null;
  answer_type: string | null;
  validation_hint: string | null;
}

function parseQuestions(data: unknown): RawQuestion[] {
  if (!Array.isArray(data)) {
    throw new Error("Question extraction did not return an array");
  }

  for (let i = 0; i < data.length; i++) {
    const q = data[i];
    if (!q || typeof q !== "object") {
      throw new Error(`Question at index ${i} is not an object`);
    }
    if (typeof q.question_number !== "string" && typeof q.question_number !== "number") {
      throw new Error(`Question at index ${i} missing question_number`);
    }
    if (typeof q.original_text !== "string" || !q.original_text.trim()) {
      throw new Error(`Question at index ${i} missing original_text`);
    }
    // Coerce question_number to string
    q.question_number = String(q.question_number);
  }

  return data as RawQuestion[];
}

/**
 * Pure question extraction: no database reads or writes. Used by
 * processQuestions; kept separate so it can be called without a set row.
 */
export async function extractQuestions(params: {
  parsedText: string;
  definitions: string | null;
  instructions: string | null;
}): Promise<RawQuestion[]> {
  const { parsedText, definitions, instructions } = params;
  const systemPrompt = readFileSync(QUESTIONS_PROMPT_PATH, "utf-8");

  let userPrompt = `<document>\n${parsedText}\n</document>`;
  if (definitions) {
    userPrompt += `\n\n<definitions>\n${definitions}\n</definitions>`;
  }
  if (instructions) {
    userPrompt += `\n\n<instructions>\n${instructions}\n</instructions>`;
  }

  return callModelJson(
    {
      systemPrompt,
      userPrompt,
      model: "sonnet",
      purpose: "discovery.questions",
      timeoutMs: 600_000,
    },
    parseQuestions,
  );
}

export async function processQuestions(params: {
  discoverySetId: string;
  parsedText: string;
  definitions: string | null;
  instructions: string | null;
}): Promise<{ questionCount: number }> {
  const { discoverySetId, parsedText, definitions, instructions } = params;

  // Step 1: Extract metadata
  const metadata = await extractMetadata(parsedText);

  // Step 2: Update discovery_set with metadata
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

  // Step 3: Extract questions
  const questions = await extractQuestions({ parsedText, definitions, instructions });

  // Step 4: Insert questions into database
  if (questions.length > 0) {
    const values = questions.map((q, idx) => ({
      discoverySetId,
      questionNumber: q.question_number,
      originalText: q.original_text,
      simplifiedText: q.simplified_text || null,
      questionType: q.question_type || "interrogatory",
      isObjectionable: q.is_objectionable ?? false,
      objectionGrounds: normalizeGrounds(q.objection_grounds).join(",") || null,
      subParts: q.sub_parts || null,
      answerType: q.answer_type || "text",
      validationHint: q.validation_hint || null,
      sortOrder: idx + 1,
    }));

    await db.insert(discoveryQuestions).values(values);
  }

  // Step 5: Update status to staff_review
  await db
    .update(discoverySets)
    .set({
      status: "staff_review",
      updatedAt: new Date(),
    })
    .where(eq(discoverySets.id, discoverySetId));

  return { questionCount: questions.length };
}
