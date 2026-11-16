import { readFileSync } from "fs";
import { join } from "path";
import { callModelJson } from "./model-provider";

const VALIDATE_PROMPT_PATH = join(
  process.cwd(),
  "src/lib/discovery/prompts/validate-answer.md",
);

export interface ValidationResult {
  /** "unchecked": the validator itself errored, so nothing was judged (stage 0 item 8). */
  status: "pass" | "needs_attention" | "fail" | "unchecked";
  message: string;
  details: {
    what_was_asked: string;
    what_was_answered: string;
    what_is_missing: string | null;
  };
}

/** Returned when the validator errors: never "pass", which would pretend a check ran. */
const UNCHECKED_VALIDATION: ValidationResult = {
  status: "unchecked",
  message: "Not checked",
  details: {
    what_was_asked: "Unknown",
    what_was_answered: "Unknown",
    what_is_missing: null,
  },
};

function parseValidationResult(data: unknown): ValidationResult {
  if (!data || typeof data !== "object") {
    throw new Error("Validation result is not an object");
  }

  const obj = data as Record<string, unknown>;

  const validStatuses = ["pass", "needs_attention", "fail"];
  if (typeof obj.status !== "string" || !validStatuses.includes(obj.status)) {
    throw new Error(`Invalid validation status: ${obj.status}`);
  }

  if (typeof obj.message !== "string" || !obj.message.trim()) {
    throw new Error("Validation result missing message");
  }

  const details = obj.details as Record<string, unknown> | undefined;
  if (!details || typeof details !== "object") {
    throw new Error("Validation result missing details");
  }

  return {
    status: obj.status as ValidationResult["status"],
    message: obj.message,
    details: {
      what_was_asked: typeof details.what_was_asked === "string"
        ? details.what_was_asked
        : "Not specified",
      what_was_answered: typeof details.what_was_answered === "string"
        ? details.what_was_answered
        : "Not specified",
      what_is_missing: typeof details.what_is_missing === "string"
        ? details.what_is_missing
        : null,
    },
  };
}

export async function validateAnswer(params: {
  originalQuestion: string;
  definitions: string | null;
  instructions: string | null;
  clientAnswer: string;
  answerType: string;
}): Promise<ValidationResult> {
  const { originalQuestion, definitions, instructions, clientAnswer, answerType } = params;

  // Skip validation for empty answers — they will be caught by the UI
  if (!clientAnswer || !clientAnswer.trim()) {
    return {
      status: "fail",
      message: "This question has not been answered yet.",
      details: {
        what_was_asked: "See the question above",
        what_was_answered: "No answer provided",
        what_is_missing: "A complete answer to the question",
      },
    };
  }

  try {
    const systemPrompt = readFileSync(VALIDATE_PROMPT_PATH, "utf-8");

    let userPrompt = `<question>\n${originalQuestion}\n</question>\n\n`;
    userPrompt += `<answer_type>${answerType}</answer_type>\n\n`;

    if (definitions) {
      userPrompt += `<definitions>\n${definitions}\n</definitions>\n\n`;
    }

    if (instructions) {
      userPrompt += `<instructions>\n${instructions}\n</instructions>\n\n`;
    }

    userPrompt += `<client_answer>\n${clientAnswer}\n</client_answer>`;

    const result = await callModelJson(
      {
        systemPrompt,
        userPrompt,
        model: "sonnet",
        purpose: "discovery.validate",
        timeoutMs: 60_000,
      },
      parseValidationResult,
    );

    return result;
  } catch (error) {
    console.error("[validate-answer] Validation failed, returning unchecked:", error);
    return UNCHECKED_VALIDATION;
  }
}
