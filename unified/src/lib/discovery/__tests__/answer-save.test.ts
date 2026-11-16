import { describe, it, expect, beforeAll, afterAll, beforeEach, afterEach } from "vitest";
import fs from "node:fs";
import path from "node:path";
import type { Pool, PoolClient } from "pg";

// Stage 3 save-on-leave + check-on-save, against the dev DB inside a transaction
// that is always rolled back. Fixtures are fictitious and sit on the dev-only
// matter "TEST, Discovery Sandbox". Skipped when there is no DATABASE_URL.
const envFile = path.resolve(__dirname, "../../../../.env.local");
if (!process.env.DATABASE_URL && fs.existsSync(envFile)) {
  const m = fs.readFileSync(envFile, "utf8").match(/^DATABASE_URL=(.*)$/m);
  if (m) process.env.DATABASE_URL = m[1].trim();
}
const hasDb = !!process.env.DATABASE_URL && /_dev\b/.test(process.env.DATABASE_URL);
const TEST_MATTER = "4cc9ad61-0caa-4c82-8610-ddc9ff064a25";

describe.skipIf(!hasDb)("discovery answer save + matter flags (dev DB, rolled back)", () => {
  let pool: Pool;
  let c: PoolClient;
  let setId: string;
  let questionId: string;
  let lib: typeof import("../answer-save");
  let flags: typeof import("../matter-flags");

  const historyCount = async () =>
    Number(
      (await c.query("SELECT count(*) FROM discovery_answer_history WHERE question_id = $1", [questionId]))
        .rows[0].count,
    );
  const save = (answer: string) =>
    lib.saveClientAnswer(c, { questionId, setId, answer, savedBy: "vitest@example.invalid" });
  const check = (status: "pass" | "fail") => ({
    status,
    message: "m",
    details: { what_was_asked: "a", what_was_answered: "b", what_is_missing: "Missing: dates" },
  });

  beforeAll(async () => {
    ({ pool } = await import("@/lib/db"));
    lib = await import("../answer-save");
    flags = await import("../matter-flags");
  });
  afterAll(async () => {
    await pool?.end();
  });

  beforeEach(async () => {
    c = await pool.connect();
    await c.query("BEGIN");
    setId = (
      await c.query(
        `INSERT INTO discovery_sets (matter_id, set_type, source_filename, status, created_by)
         VALUES ($1, 'questions_to_client', 'vitest-fixture.pdf', 'in_progress', 'vitest') RETURNING id`,
        [TEST_MATTER],
      )
    ).rows[0].id;
    questionId = (
      await c.query(
        `INSERT INTO discovery_questions (discovery_set_id, question_number, original_text)
         VALUES ($1, '1', 'List every address where you lived in the past 5 years.') RETURNING id`,
        [setId],
      )
    ).rows[0].id;
  });
  afterEach(async () => {
    await c.query("ROLLBACK");
    c.release();
  });

  it("unchanged text writes no history row; a real change writes exactly one", async () => {
    expect(await save("")).toEqual({ found: true, changed: false, needsCheck: false }); // null == ""
    expect(await historyCount()).toBe(0);

    expect(await save("12 Elm St, 2021-2026")).toMatchObject({ changed: true, needsCheck: true });
    expect(await save("12 Elm St, 2021-2026")).toMatchObject({ changed: false });
    expect(await save("12 Elm St, 2021-2026")).toMatchObject({ changed: false });
    expect(await historyCount()).toBe(1);

    await save("12 Elm St, Jan 2021 to now");
    expect(await historyCount()).toBe(2);
    const v = await c.query(
      "SELECT version_number FROM discovery_answer_history WHERE question_id = $1 ORDER BY 1",
      [questionId],
    );
    expect(v.rows.map((r) => r.version_number)).toEqual([1, 2]);
  });

  it("a text change clears the old check; a stale check never lands", async () => {
    await save("first answer");
    expect(await lib.writeValidationIfCurrent(c, questionId, "first answer", check("fail"))).toBe(true);
    let q = (await c.query("SELECT validation_status, validation_details FROM discovery_questions WHERE id = $1", [questionId])).rows[0];
    expect(q.validation_status).toBe("fail");
    expect(q.validation_details.what_is_missing).toBe("Missing: dates");

    await save("second answer");
    q = (await c.query("SELECT validation_status FROM discovery_questions WHERE id = $1", [questionId])).rows[0];
    expect(q.validation_status).toBeNull();

    // The slow check of "first answer" finishes late: guarded out.
    expect(await lib.writeValidationIfCurrent(c, questionId, "first answer", check("pass"))).toBe(false);
    q = (await c.query("SELECT validation_status FROM discovery_questions WHERE id = $1", [questionId])).rows[0];
    expect(q.validation_status).toBeNull();

    expect(await lib.writeValidationIfCurrent(c, questionId, "second answer", check("pass"))).toBe(true);
    const h = await c.query(
      "SELECT answer_text, validation_status FROM discovery_answer_history WHERE question_id = $1 ORDER BY version_number",
      [questionId],
    );
    expect(h.rows).toEqual([
      { answer_text: "first answer", validation_status: "fail" },
      { answer_text: "second answer", validation_status: "pass" },
    ]);
  });

  it("an unchanged non-empty answer with no result is re-checked", async () => {
    await save("answer");
    expect(await save("answer")).toEqual({ found: true, changed: false, needsCheck: true });
    await lib.writeValidationIfCurrent(c, questionId, "answer", check("pass"));
    expect(await save("answer")).toEqual({ found: true, changed: false, needsCheck: false });
  });

  it("matter flags: Client completed / Client supplement come and go with state", async () => {
    // Neutralise any real state on the sandbox matter (rolled back).
    await c.query(
      `DELETE FROM discovery_supplements s USING discovery_sets ds
        WHERE ds.id = s.discovery_set_id AND ds.matter_id = $1`,
      [TEST_MATTER],
    );
    await c.query(
      `UPDATE discovery_sets SET status = 'in_progress' WHERE matter_id = $1 AND status = 'submitted'`,
      [TEST_MATTER],
    );
    await c.query(
      `UPDATE discovery_sets SET firm_review_done_at = NULL, attorney_approved_at = NULL WHERE matter_id = $1`,
      [TEST_MATTER],
    );
    expect(await flags.getMatterDiscoveryFlags(TEST_MATTER, c)).toEqual([]);

    await c.query(`UPDATE discovery_sets SET status = 'submitted' WHERE id = $1`, [setId]);
    expect(await flags.getMatterDiscoveryFlags(TEST_MATTER, c)).toEqual([flags.CLIENT_COMPLETED_FLAG]);

    // An opposing_answers set at "submitted" is not a client completion.
    await c.query(`UPDATE discovery_sets SET set_type = 'opposing_answers' WHERE id = $1`, [setId]);
    expect(await flags.getMatterDiscoveryFlags(TEST_MATTER, c)).toEqual([]);
    await c.query(`UPDATE discovery_sets SET set_type = 'questions_to_client' WHERE id = $1`, [setId]);

    const supId = (
      await c.query(
        `INSERT INTO discovery_supplements (question_id, discovery_set_id, text, created_by_client)
         VALUES ($1, $2, 'Moved in October', 'vitest@example.invalid') RETURNING id`,
        [questionId, setId],
      )
    ).rows[0].id;
    expect(await flags.getMatterDiscoveryFlags(TEST_MATTER, c)).toEqual([
      flags.CLIENT_COMPLETED_FLAG,
      flags.CLIENT_SUPPLEMENT_FLAG,
    ]);

    await c.query(`UPDATE discovery_supplements SET reviewed_at = now() WHERE id = $1`, [supId]);
    expect(await flags.getMatterDiscoveryFlags(TEST_MATTER, c)).toEqual([flags.CLIENT_COMPLETED_FLAG]);

    // The list query form (column reference) agrees with the single-matter form.
    const list = await c.query(
      `SELECT ${flags.matterDiscoveryFlagsSql("m.id")} AS f FROM matters m WHERE m.id = $1`,
      [TEST_MATTER],
    );
    expect(list.rows[0].f).toEqual([flags.CLIENT_COMPLETED_FLAG]);
  });
});
