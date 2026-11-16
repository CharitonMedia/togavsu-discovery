# PRD: ROGs / RFP discovery from the matter documents page

**Owner:** Patrick Nolan. **Reviewer:** Erin Nolan. **Date:** 2026-10-29.
**Repo:** `/mnt/claude-workspace/nolan-pms/nolan-pms-unified` (dev clone, dev DB `nolan_pms_v3_dev`). Build in dev; promote to prod per this repo's `CLAUDE.md`.
**Reference build to match:** the original intake portal, running at https://intake-v1.nemolegal.com/admin/discovery (code: `/mnt/claude-workspace/client-portal`, branch `intake-v1-subdomain`). Its screens are the model for look and flow.

Every decision below is settled. Build it in the stage order given; don't stop for questions inside a stage.

---

## 1. What this replaces and what it keeps

The staff portal already has most of the engine. A recon on 2026-10-29 found:

- **Works now:** parse, metadata and question extraction (`lib/discovery/process-questions.ts`, `prompts/extract-*.md`); staff review screen (`components/discovery/SetDetailClient.tsx`); client answer flow with per-question saves, per-question uploads filed to matter documents, and a history row for every save (`components/portal/DiscoverySetAnswerFlow.tsx`, `api/portal/discovery/sets/*`, table `discovery_answer_history`); answer checking against the call of the question plus the document's definitions and instructions (`lib/discovery/validate-answer.ts`); opposing-answers analysis passes (`lib/discovery/process-analysis.ts`); motion to compel generator (`lib/discovery/generate-motion.ts` + `.py`, `templates/motion-to-compel.docx`); in-app DOCX editor with versions and LibreOffice PDF export (`app/documents/[id]/edit`, `api/documents/[id]/pdf`); contacts API (`POST api/contacts`).
- **Missing or broken:** no way to start from a document already in the matter; no autosave on leave; validation errors fall back to a silent "pass"; no staff view of answer history or diffs; staff edits aren't versioned; export is DOCX only and hardcodes the client as Respondent; objection list is a hardcoded constant whose keys don't match the extraction prompt's grounds; privilege log only exists for RFP productions; no completion flags on the matter page; notify recipients aren't set; entities never reach contacts; no Golden Rule letter; motion isn't filed to the matter; one model for every pass; client email link points at `/dashboard/discovery/{id}` instead of the real portal route; `prompts/analyze-answers.md` is orphaned.

Build on the existing pieces. Don't rewrite what works.

**Remove:** the staff-portal sandbox page added 2026-10-29 (`app/discovery/sandbox`, `api/discovery/sandbox`, `components/discovery/DiscoverySandboxClient.tsx`, `lib/discovery/sandbox-jobs.ts`, its link in `RfpReceivedIndexClient.tsx`). Keep `extractQuestions()` in `process-questions.ts`; it's used below.

**Out of scope:** the RFP-received productions module (`rfp_*` tables, Tier 1/Tier 2), `criminal_packet` sets, doc-tender.

---

## 2. Ground rules for the build

1. Dev clone and dev DB only. Test with fictitious documents only; never a client matter, client document or client name. Make a matter in the dev DB named `TEST, Discovery Sandbox` for testing and use only that.
2. Short stages, built in dev and promoted to prod. Each stage ends with: tests green, `npx next build` green in dev, `pm2 restart nlf-unified-dev`, QC in dev, a commit and tag `rogs-rfp-stage-N`, promotion to prod per `CLAUDE.md` (fetch the tag in the prod checkout, build, `pm2 restart nlf-unified`, verify), and an email to pnolan@nemolegal.com saying what changed, where to look in prod, and the rollback tag.
3. Every action in this PRD gets an API route, usable by staff session or by an agent with `Authorization: Bearer $DISCOVERY_AGENT_TOKEN` (new env var; add the check to `lib/discovery/api-auth.ts`). Document each route in `docs/api/discovery.md`.
4. Anything that stops or needs a person sends an email; a status chip alone doesn't count.
5. File every generated document (form PDF, response DOCX and PDF, privilege log, motion, Golden Rule letter, analysis report) into the matter's documents, never only to disk.
6. Run `BUGS.md` per the bug-report skill for anything found and not fixed.
7. Commit by explicit path. Never `git add -A`.
8. **Recon first.** Before stage 0, and again at the start of each stage, a recon agent reads the code this stage touches and checks every claim this PRD makes about it (file paths, function names, columns, current behavior). It writes `recon-rogs-rfp.md` in the repo root, one dated section per stage: what matches the PRD, what doesn't, and how the stage adjusts. A mismatch that changes what gets built goes in that file before any code moves; the build follows the code as it is, not the PRD's description of it.
9. **Reporter.** A Haiku subagent (model `haiku`) keeps the build log, `build-log-rogs-rfp.md` in the repo root. Claude Code hands it a short note after every step; it appends a dated entry with: what was built, commands run and their result, problems hit, the solution chosen and the alternatives rejected, and the commit. Each stage closes with a summary entry (what shipped, what's open, rollback tag). The reporter writes only that file and never edits code. Its file is committed with each stage, and the stage-end email links it.

---

## 3. Stage 0: plumbing

1. **Remove the sandbox** (section 1).
2. **Inference settings on the Settings page.** All inference configuration for the PMS moves to one **Inference** section of the Settings page, stored in `firm_settings` so changes apply without a restart:
   - PMS-wide default: provider and model.
   - Per-purpose overrides, each `provider:model`, grouped by feature: discovery passes (`parse`, `metadata`, `questions`, `validate`, `inventory`, `people`, `sufficiency`, `consistency`, `candor`), meeting prep, and every other AI caller in the PMS (inventory them with a repo search for the model-provider and any direct provider calls).
   - Blank override means use the default. Env vars stay only as the fallback when settings are empty.
   - Add a `pass`/`purpose` option to `lib/discovery/model-provider.ts` that resolves from these settings. Log provider, model, purpose, tokens and ms per call.
   - `GET/PUT api/settings/inference` for agents.
   - Set the discovery default to `openai:gpt-6.1-terra`. This closes BUG-033.
3. **WordCraft converter.** Build `wordcraft-cli` (source: `/mnt/claude-workspace/Artcraft/Wordcraft/LawCraft/wordcraft/apps/wordcraft-cli`) on LawLab, not Render-1; install the binary on Render-1 at `/home/patrick/.local/bin/wordcraft-cli`; record the version in `docs/`. It converts DOCX, DOC (read), ODT, RTF, HTML and MD to PDF headless: `wordcraft-cli convert in.docx out.pdf`. Wrap it in `lib/convert/wordcraft.ts` with a timeout. The existing LibreOffice container stays as the fallback when WordCraft errors or reports dropped content.
4. **Word files that won't open.** In `parseDocument`, when mammoth throws or the file is `.doc`, convert with `wordcraft-cli` to `.docx` (LibreOffice as fallback), then run mammoth on the result. Unit test with a `.doc` and a Strict OOXML `.docx`.
5. **Upload limits, findable in one place.** Inventory every upload size limit in the PMS (route constants, form-data parsers, client-side checks, `next.config` body limits, and the nginx `client_max_body_size` for intake, staff and portal). Move the app-side limits to one config, `lib/upload-limits.ts`, and tag every place a limit is enforced, in code and in nginx, with the comment `UPLOAD-LIMIT-MARKER` so `grep -rn UPLOAD-LIMIT-MARKER` finds them all. Record each one (file, line, current value, what it guards) in `docs/upload-limits.md`, with a section titled "Large-file upload system (planned)" stating the goal: multi-gigabyte uploads (for example a 1.3 GB zip of images) saving straight to the client folder on Render-1 or the NLF925, not built yet. Every later change to a limit updates that sheet.
6. **Notify recipients.** Set `DISCOVERY_NOTIFY_RECIPIENTS=pnolan@nemolegal.com,enolan@nemolegal.com` in dev and prod env.
7. **Fix the client link** in `api/matters/[id]/discovery/[setId]/notify` to the real portal route, built from the portal base URL already in env. Test that the emailed link opens the set.
8. **Validation failures stop pretending.** When `validate-answer` errors, return `unchecked`, not `pass`; the client sees no red box and no green; staff see "not checked" on that question.

---

## 4. Stage 1: the entry point

1. **ROGs / RFP button** in `components/matters/MatterDocsList.tsx`: on each document row (PDF, DOC, DOCX only), and in the bulk bar when exactly one such document is selected.
2. Click opens a pop-up with two buttons: **Requests received** and **Answers received**. Requests received creates a `questions_to_client` set; Answers received creates an `opposing_answers` set.
3. New route `POST api/matters/[id]/discovery/from-document` with `{ documentId, setType }`. It creates the set with `source_document_id = documentId` (no copy of the file), then starts processing (same code as the existing process route). Returns `{ setId }`; the UI goes to the set page and shows progress.
4. The set page shows the detected type (interrogatories, requests for production, or both) from `extract-metadata`, with a dropdown to correct it. Store the correction on the set.
5. The source document's row in the Documents list gets a small "ROGs/RFP" badge linking to its set or sets.
6. Retire the manual upload path on `/matters/[id]/discovery` in favor of this; keep its route for the API.

---

## 5. Stage 2: requests received, firm review before the client sees anything

1. After processing, the set sits at `staff_review`. The staff screen (`SetDetailClient.tsx`) shows, in this order: the instructions, the definitions, then each question with its plain-language version and objection flags. Staff can edit the plain-language version, split or merge questions, and add a hint line under any question.
2. The **client form** is generated from the reviewed set and filed into the matter's documents as a PDF ("Discovery questions for [client]"), so the form lives with the matter.
3. **Share to client portal** is a separate button from review. It is enabled only after a staff member clicks **Approved for client**. Sharing sends the client email (fixed link, stage 0) and sets `sent_to_client`.

---

## 6. Stage 3: the client answers

1. **Form layout** in the portal: instructions on top (collapsible after first read), definitions below them, then each question with its answer box directly underneath and an **Upload supporting documents** control on that question.
2. **Save on leave.** Save when the answer box loses focus, on Next/Back/sidebar jumps (already), on `visibilitychange` to hidden, and on `pagehide` via `navigator.sendBeacon` to the answers route. Every save writes a `discovery_answer_history` row (already does).
3. **Check on save.** Run `validate-answer` on every save, not only on Next. Pass the original question, the document's definitions and instructions, the answer and the question's answer type (already passed). The prompt must check (a) the call of the question, every element it asks for (example: "every address in the past 5 years" needs full street address and date range for each), and (b) the document's own definitions as written (example: "identify" as the definitions define it).
4. **When it falls short:** outline the answer box in bright red (#FF1A1A, 3px) and show this note beside it, word for word:
   > Answering the question completely doesn't mean your answer is going to the other party. Failing to answer the question means the firm will have to spend more time talking with you and building the answer for you. It's better to over-disclose here now than under-disclose.
   Under it, one line from the checker naming what's missing ("Missing: dates for each address"). It never blocks saving or moving on.
5. **Uploads:** magic-byte check, filed to the matter's documents, tied to the question (as built). Raise the per-file limit from 10 MB to 100 MB through `lib/upload-limits.ts`, marked `UPLOAD-LIMIT-MARKER` and recorded in `docs/upload-limits.md` (stage 0) (the portal's nginx already allows 300 MB; confirm the streamed upload path holds at 100 MB with a test file). A file over the limit is refused before upload with this message: "This file is larger than 100 MB. Please call or email the office and we'll arrange another way to get it to us." The refusal also emails Patrick and Erin with the client, matter, question and file name and size, so someone follows up.
6. **Submit** sets `submitted` and `client_submitted_at` (already). Then: email Patrick and Erin ("[Client] finished discovery answers, [matter number]") with a link to the set, and put a red **Client completed: review** flag on the matter page header and on the matter's row in the matters list.
7. **Before submit**, the client edits freely; every change saves a version. **After submit**, answers lock.
8. **Supplements (duty to supplement, Missouri Rule 56.01(e)).** After submit, and after the response has been served, each answer in the portal shows a **Supplement this answer** checkbox. Checking it opens a small text box for the supplemental answer, plus the same upload control. **Send** returns it to the firm. Supplements are stored separately (new table `discovery_supplements`: `question_id`, `text`, `files`, `created_at`, plus the firm's reviewed version), never over the original answer. Each one emails Patrick and Erin and puts a **Client supplement: review** flag on the matter. Staff review it the same way as answers (notes, objection, privilege, firm version), and stage 5 builds a **Supplemental Answers** document containing only the supplemented questions.

---

## 7. Stage 4: Erin's review, then Patrick's

1. **Per-question review panel** on the staff set screen: the client's current answer; a **History** toggle showing every saved version with a word-level diff between consecutive versions (new route `GET api/matters/[id]/discovery/[setId]/questions/[qid]/history`); the client's uploads; a notes box; a **Come back to this** checkbox; **Object**; **Claim privilege**.
2. **Firm answer, separate from the client's.** New table `discovery_firm_answers` (`question_id`, `version`, `text`, `edited_by`, `edited_at`). Staff edits write a new version here and never touch `client_answer` or its history. From the first firm version on, every staff view and every export shows the latest firm version, with the client's answer one click away. Migrate existing `attorney_edited_answer` values in as version 1.
3. **Objection library.** New table `discovery_objections` (`key`, `label`, `text`, `active`, `sort`), seeded from `MISSOURI_OBJECTION_TEMPLATES` plus the six grounds the extraction prompt uses, merged so every prompt ground maps to one library key. Update `prompts/extract-questions.md` to emit library keys. Settings page **Discovery objections** to add, edit and retire entries. **Object** opens a picker; the chosen text drops into an editable box so it can be made specific to the question; saved per question.
4. **Privilege log.** **Claim privilege** asks for privilege type, basis, and the date, author and recipients of what's withheld. The set's privilege log builds from these entries in the form Missouri Rule 56.01(b)(6) requires (claim made expressly, nature described enough to assess it without revealing the privileged content). It exports with the response (stage 5).
5. **Review flags.** Erin clicks **Firm review done** when she's through: the matter flag changes to **Erin reviewed: attorney review**, and Patrick gets an email. Patrick clicks **Attorney approved**: the flag clears and the set moves to `ready`. Routes for each.

---

## 8. Stage 5: output

1. **Export** builds the response DOCX from the firm answers (falling back to client answers where no firm version exists), with objections, the privilege log as an exhibit, signature block and certificate of service from the firm's PMS templates. Pull the client's party role (Petitioner, Respondent, Plaintiff, Defendant) from the matter; never hardcode it.
2. File the DOCX into the matter's documents. It opens in the in-app DOCX editor for changes, keeps editor versions, and downloads for WordCraft.
3. **Make final PDF** on that document converts it with `wordcraft-cli` (LibreOffice fallback, stage 0) and files the PDF beside the DOCX. The PDF is what goes out; the DOCX is the working copy.
4. Supplemental Answers documents (stage 3, item 8) export the same way: DOCX working copy plus final PDF.

---

## 9. Stage 6: answers received (from the other side)

Run as separate passes, each with its own model setting (stage 0). Store each pass's output on the set's `analysis` and show each as its own tab on the set screen.

1. **Split:** each question with its answer, plus the instructions and definitions.
2. **Inventory:** every question marked **answered**, **objected**, or **blank**. All objections compile with their question and answer into the motion to compel from `templates/motion-to-compel.docx`; fill caption, parties, case number and county from the matter, and one section per objected question (question, answer, objection). File the motion DOCX to the matter.
3. **People:** every person named, with the context where they appear and any contact information given (address, phone, email), who they are and their relationship to the parties. Show as a list with **Add to contacts** per row, which calls `POST api/contacts` with the matter link and party role `witness` (editable before saving) and marks the row added. Export the list for interview scheduling (CSV and PDF filed to the matter).
4. **Sufficiency:** for each answered question, did it meet the call of the question; if not, what's missing and why. Produces the deficiency list and a **Golden Rule letter** to opposing counsel listing each unanswered and incomplete answer, drafted from a new firm template `templates/golden-rule-letter.docx` on firm letterhead, filed to the matter as DOCX.
5. **Consistency:** conflicts in stated facts across answers (dates, amounts, names, places), each with both quoted passages and their question numbers.
6. **Candor (internal, experimental):** answers that read as evasive or slippery, with the reason. Labeled "Internal: speculative" everywhere it shows. Never included in any outgoing document.
7. **Report:** one PDF combining all six passes, filed to the matter; email Patrick and Erin with the link when it's done. Wire the orphaned `prompts/analyze-answers.md` in or delete it.

---

## 10. Stage 7: model comparison

1. Build three fictitious sets of served ROGs/RFP and three fictitious opposing-answer sets (made-up parties, no client data), with a written answer key for each: the right question count and split, the right objection flags, the known deficiencies, the planted inconsistencies.
2. Run every pass on all six documents with `openai:gpt-6.1-terra`, `openai:gpt-6.1-sol` and `xai:grok-4.7`. One supervised run per model, not one long batch.
3. Score against the answer key: errors of fact or law, missed questions, missed deficiencies, missed inconsistencies, false flags. Also cost and time per document.
4. Deliver a one-page comparison filed in `docs/` and emailed to Patrick. Patrick picks the per-pass defaults on the Settings page Inference section.
5. Also compare WordCraft and LibreOffice PDF output on the same response documents (layout fidelity, time); note any document WordCraft mangles.

---

## 11. Done means

All stages promoted to prod, and in prod: a fictitious ROGs/RFP set run from the matter documents page through client answers, Erin review, attorney approval, DOCX and PDF output; and a fictitious answers set run through all six passes with the report, motion, Golden Rule letter and contact adds filed to the test matter. Then delete the test matter's data from prod.

## Deferred

Recorded 2026-10-29 at the end of the build (Stages 0-7 built and tagged in dev).

- Prod promotion of Stages 0-7 and the prod Done-means E2E: blocked; the auto-mode permission check refused the prod deploy step. Waiting on Patrick: grant the permission, or run the promote commands himself (listed in `/mnt/claude-workspace/session-memory/handoffs/2026-10-29-rogs-rfp-build.md`).
- 10.4 email of the model comparison: not sent, per Patrick ("I don't want email"). The page is `docs/model-comparison.md`.
- Live nginx UPLOAD-LIMIT-MARKER comments need sudo; commands in `docs/upload-limits.md`.
- WordCraft keep-with-next: WordCraft orphans headings, so the filed response PDF uses LibreOffice. Return it to WordCraft once WordCraft honors keep-with-next.
- Requests for Admission: the answers split doesn't recognize "REQUEST FOR ADMISSION NO. n" lines yet.
- People pass excludes organizations (ER, ambulance district); the Stage 7 answer keys expected them. Left as built.
- Agent Bearer token is not allowed on `/api/documents/[id]/pdf` (middleware carve-out covers discovery and inference routes only).
- Legal wording for Patrick to review: motion template uses the pre-2020 "reasonably calculated" standard and cites "Mo Court Rule 61.01 (5) (1)"; the Golden Rule letter cites no rule.
