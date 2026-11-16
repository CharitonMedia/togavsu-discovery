/** Stage 0 item 8: a validator error is "unchecked", never a fake "pass". */
import { describe, expect, it, vi } from "vitest";

vi.mock("../model-provider", () => ({ callModelJson: vi.fn() }));

import { callModelJson } from "../model-provider";
import { validateAnswer } from "../validate-answer";

const ARGS = {
  originalQuestion: "State your address.",
  definitions: null,
  instructions: null,
  clientAnswer: "123 Main St",
  answerType: "text",
};

describe("validateAnswer", () => {
  it("returns unchecked when the model call fails", async () => {
    vi.mocked(callModelJson).mockRejectedValueOnce(new Error("openai HTTP 500: boom"));
    vi.spyOn(console, "error").mockImplementation(() => {});
    const r = await validateAnswer(ARGS);
    expect(r.status).toBe("unchecked");
    expect(r.status).not.toBe("pass");
  });

  it("passes the validate purpose and returns the model's verdict when it works", async () => {
    const verdict = {
      status: "pass" as const,
      message: "Complete.",
      details: { what_was_asked: "a", what_was_answered: "b", what_is_missing: null },
    };
    vi.mocked(callModelJson).mockResolvedValueOnce(verdict);
    await expect(validateAnswer(ARGS)).resolves.toEqual(verdict);
    expect(vi.mocked(callModelJson).mock.calls.at(-1)?.[0]).toMatchObject({ purpose: "discovery.validate" });
  });
});
