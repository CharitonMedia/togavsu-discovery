import { describe, it, expect, beforeAll, afterAll, beforeEach, afterEach } from "vitest";
import fs from "node:fs";
import path from "node:path";
import type { Pool, PoolClient } from "pg";

// Stage 4 firm answers + review flags, against the dev DB inside a transaction
// that is always rolled back. Fictitious fixtures on "TEST, Discovery Sandbox".
const envFile = path.resolve(__dirname, "../../../../.env.local");
if (!process.env.DATABASE_URL && fs.existsSync(envFile)) {
  const m = fs.readFileSync(envFile, "utf8").match(/^DATABASE_URL=(.*)$/m);
  if (m) process.env.DATABASE_URL = m[1].trim();
}
const hasDb = !!process.env.DATABASE_URL && /_dev\b/.test(process.env.DATABASE_URL);
const TEST_MATTER = "4cc9ad61-0caa-4c82-8610-ddc9ff064a25";

describe.skipIf(!hasDb)("firm review (dev DB, rolled back)", () => {
  let pool: Pool;
  let c: PoolClient;
  let setId: string;
  let questionId: string;
  let lib: typeof import("../firm-review");
  let flags: typeof import("../matter-flags");
  let plog: typeof import("../privilege-log");

  beforeAll(async () => {
    ({ pool } = await import("@/lib/db"));
    lib = await import("../firm-review");
    flags = await import("../matter-flags");
    plog = await import("../privilege-log");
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
        `INSERT INTO discovery_questions (discovery_set_id, question_number, original_text, client_answer)
         VALUES ($1, '1', 'State your employer.', 'Acme Widgets') RETURNING id`,
        [setId],
      )
    ).rows[0].id;
    await c.query(
      `INSERT INTO discovery_answer_history (question_id, version_number, answer_text, saved_by)
       VALUES ($1, 1, 'Acme Widgets', 'vitest@example.invalid')`,
      [questionId],
    );
  });
  afterEach(async () => {
    await c.query("ROLLBACK");
    c.release();
  });

  it("firm answers version up, latest wins, client answer and history untouched", async () => {
    expect((await lib.latestFirmAnswers(c, [questionId])).size).toBe(0);
    expect(await lib.saveFirmAnswer(c, { questionId, text: "Acme Widgets, Inc.", editedBy: "s1" })).toEqual({ version: 1, changed: true });
    expect(await lib.saveFirmAnswer(c, { questionId, text: "Acme Widgets, Inc.", editedBy: "s1" })).toEqual({ version: 1, changed: false });
    expect(await lib.saveFirmAnswer(c, { questionId, text: "Acme Widgets, Inc., since 2019", editedBy: "s2" })).toEqual({ version: 2, changed: true });

    const latest = (await lib.latestFirmAnswers(c, [questionId])).get(questionId);
    expect(latest).toMatchObject({ version: 2, text: "Acme Widgets, Inc., since 2019", editedBy: "s2" });

    const q = (await c.query("SELECT client_answer, attorney_edited_answer FROM discovery_questions WHERE id = $1", [questionId])).rows[0];
    expect(q).toEqual({ client_answer: "Acme Widgets", attorney_edited_answer: null });
    const h = await c.query("SELECT answer_text FROM discovery_answer_history WHERE question_id = $1", [questionId]);
    expect(h.rows).toEqual([{ answer_text: "Acme Widgets" }]);
  });

  it("matter flags: Client completed -> Erin reviewed -> none, status ready", async () => {
    // Neutralise real state on the sandbox matter (rolled back).
    await c.query(`DELETE FROM discovery_supplements s USING discovery_sets ds WHERE ds.id = s.discovery_set_id AND ds.matter_id = $1`, [TEST_MATTER]);
    await c.query(
      `UPDATE discovery_sets SET status = 'in_progress', firm_review_done_at = NULL, attorney_approved_at = NULL
        WHERE matter_id = $1 AND id <> $2`,
      [TEST_MATTER, setId],
    );
    const args = { matterId: TEST_MATTER, setId, actor: "s1" };

    // Not submitted: review done refused, approve refused.
    expect(await lib.markFirmReviewDone(c, args)).toMatchObject({ ok: false, status: 409 });
    expect(await flags.getMatterDiscoveryFlags(TEST_MATTER, c)).toEqual([]);

    await c.query(`UPDATE discovery_sets SET status = 'submitted', client_submitted_at = now() WHERE id = $1`, [setId]);
    expect(await flags.getMatterDiscoveryFlags(TEST_MATTER, c)).toEqual([flags.CLIENT_COMPLETED_FLAG]);
    expect(await lib.approveSet(c, args)).toMatchObject({ ok: false, status: 409 });

    expect(await lib.markFirmReviewDone(c, args)).toMatchObject({ ok: true, already: false });
    expect(await lib.markFirmReviewDone(c, args)).toMatchObject({ ok: true, already: true });
    expect(await flags.getMatterDiscoveryFlags(TEST_MATTER, c)).toEqual([flags.FIRM_REVIEWED_FLAG]);

    expect(await lib.approveSet(c, args)).toMatchObject({ ok: true, already: false });
    expect(await flags.getMatterDiscoveryFlags(TEST_MATTER, c)).toEqual([]);
    const s = (await c.query("SELECT status, attorney_approved_by FROM discovery_sets WHERE id = $1", [setId])).rows[0];
    expect(s).toEqual({ status: "ready", attorney_approved_by: "s1" });

    // The supplement flag is independent of review.
    await c.query(
      `INSERT INTO discovery_supplements (question_id, discovery_set_id, text, created_by_client)
       VALUES ($1, $2, 'Changed jobs', 'vitest@example.invalid')`,
      [questionId, setId],
    );
    expect(await flags.getMatterDiscoveryFlags(TEST_MATTER, c)).toEqual([flags.CLIENT_SUPPLEMENT_FLAG]);
  });

  it("wrong matter is not found", async () => {
    const r = await lib.markFirmReviewDone(c, { matterId: "00000000-0000-4000-8000-000000000000", setId, actor: "s1" });
    expect(r).toMatchObject({ ok: false, status: 404 });
  });

  it("privilege log rows come back in question order", async () => {
    const q2 = (
      await c.query(
        `INSERT INTO discovery_questions (discovery_set_id, question_number, original_text, sort_order)
         VALUES ($1, '2', 'Produce your emails with counsel.', 2) RETURNING id`,
        [setId],
      )
    ).rows[0].id;
    for (const [qid, desc] of [[q2, "Emails with counsel"], [questionId, "Memo to file"]]) {
      await c.query(
        `INSERT INTO discovery_privilege_claims (question_id, discovery_set_id, priv_type, basis, withheld_date, description, created_by)
         VALUES ($1, $2, 'Work product', 'Rule 56.01(b)(3)', '2026-01-15', $3, 's1')`,
        [qid, setId, desc],
      );
    }
    const rows = await plog.getPrivilegeLog(setId, c);
    expect(rows.map((r) => [r.questionNumber, r.description, r.withheldDate])).toEqual([
      ["1", "Memo to file", "2026-01-15"],
      ["2", "Emails with counsel", "2026-01-15"],
    ]);
  });

  it("party label and request noun", () => {
    expect(lib.partyLabel("defendant")).toBe("Defendant");
    expect(lib.partyLabel(null)).toBe("Responding party");
    expect(lib.requestNoun("rfp")).toBe("request");
    expect(lib.requestNoun("interrogatory")).toBe("interrogatory");
  });
});
