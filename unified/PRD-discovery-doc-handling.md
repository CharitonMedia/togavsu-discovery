# PRD: Discovery Producibility, Exhibit Numbering & Privilege Marking (document handling)

**Repo:** `pattalkslaw-del/nolan-pms-unified` · dev clone `/mnt/claude-workspace/nolan-pms/nolan-pms-unified`
**Prod:** pm2 `nlf-unified` :48241 · DB `nolan_pms_v3` on `postgres_db` (R1)
**Author:** Patrick Nolan (design) · drafted with Claude
**Status:** DRAFT for Patrick review — not approved for build
**Supersedes:** the rejected "discovery document management" draft (over-built; not on disk).

**Scope note (read first):** This is document *handling* only. Marking each document discoverable or privileged, freezing an exhibit number on discoverable, stamping a derivative copy, and capturing the privilege basis. It does **not** assemble productions. Selecting the documents a request covers, Bates-numbering them into one produced file, and generating the served privilege log are a **separate later PRD**. Email-attachment handling is a separate PRD before the wiki. The wiki is its own later session.

## Authoritative Sources (conflict rule: live code wins over this PRD; on divergence CC stops and flags per the recon gate)

- **Producibility record home = the `documents` table.** Schema `src/db/schema/documents.ts` (hand-mirrored; the live DB carries columns this model omits). The mark lives here beside `doc_type_slug`, `status`, `label_locked_at`, `label_decided_by`. It is a per-document property, present for **every** document, not a sidecar.
- **DO NOT reuse `family_discovery_meta`.** That table is the doc-tender AI's discovery-*instrument* classifier (`role`/`phase`/`kind`), a sparse 1:1 sidecar populated nightly by `doc-tender/writeback.py` on ~28 of 457 documents. It is machine-owned and is not the human producibility record. Leave it to the pipeline; the `PATCH /api/documents/[id]` discovery-facet upsert stays as-is.
- **Mark/edit UI to mirror:** `src/components/matters/DocEditPopover.tsx` (opened from `src/components/matters/MatterDocsList.tsx`) → `PATCH /api/documents/[id]` in `src/app/api/documents/[id]/route.ts`.
- **Human-decision stamp precedent:** `src/lib/label-reviews.ts` `resolveLabelReview()` writes `label_locked_at` / `label_decided_by`. Producibility writes `producibility_decided_by` / `producibility_decided_at` the same way.
- **Staff doc view (read-only):** `src/app/documents/[id]/view/page.tsx`. Matter doc listing: `src/app/matters/[id]/queries.ts` `getMatterDocuments()`.
- **Permission home:** per-user flags on `staff` (`is_admin`, `role`) managed at `/settings/users` (`src/app/settings/users/page.tsx` + `src/components/FirmUsersPanel.tsx`) via `PATCH /api/settings/users/[id]` (`src/app/api/settings/users/[id]/route.ts`, dynamic `UPDATE staff SET ...`). Firm-wide role-scope enums (`firm_settings.label_review_access`, `firm_settings.zoom_dashboard_access`) exist but are firm-wide, not per-user; producibility needs per-user.
- **Recommendation-staging precedent:** `document_label_reviews` + `/labels/review` (`src/app/labels/review/page.tsx`, `src/app/labels/review/LabelReviewWorkflow.tsx`) + `POST /api/label-reviews/[id]/resolve` + `src/lib/label-reviews.ts` (loads `FOR UPDATE`, applies, marks resolved, writes event).
- **PDF tooling:** `pdf-lib ^1.17.1` present but used create-only today; **load-an-existing-PDF-and-stamp is new code** (`PDFDocument.load` + `drawText` + save). docx→pdf via `src/lib/portal/convert-to-pdf.ts` (LibreOffice-in-docker). image→pdf via pdf-lib embed. No stamp-onto-existing-PDF code exists to copy.
- **Storage / derivative-write convention:** `src/lib/matter-folder.ts` (`ensureMatterFolder`, `reserveClientUploadPath`) + `src/lib/portal/storage.ts` (`resolveStoredPath`, `resolveDocumentFilePath`, root `/mnt/storage/clients/<internal_number>`). Canonical derivative-write example: `src/lib/discovery/analysis-pdf.ts` (pdf-lib → `ensureMatterFolder` → `writeFile` → row). **Exception for our stamped copy:** it is a derivative *file* referenced by `exhibit_file_ref`, **not** a new `documents` row.
- **Matter side field:** `matters.client_position`, CHECK `plaintiff|defendant|petitioner|respondent|NULL` (`src/config/client-positions.ts`). ~5 of ~51 matters populated (the oppositional ones); the rest are NULL because they are estate-planning/transactional and never see discovery.

## 1. Problem Statement

The firm saves every client file as a document (pdf, jpg, mp4, .eml) but has no way to record which documents are discoverable and which are privileged, to freeze an exhibit number the moment a document is designated, or to capture a privilege basis for a log. Discovery is done by hand and, by Patrick's account, has never fully complied with the disclosure rules. The cost is direct: exhibit numbers assigned under pressure at hearing instead of frozen from day one, and privilege asserted with no supporting basis on record. This PRD records those per-document facts so that a later production step can assemble a compliant response from them.

## 2. Goals

1. A permitted staff member can mark **any** document discoverable or privileged, recorded as a per-document fact with who decided and when.
2. Marking a document discoverable freezes an exhibit number in the same act: numerals when we are plaintiff or petitioner, letters when we are respondent or defendant, assigned in mark order, never reused or reordered, gaps allowed.
3. The exhibit sticker lands on a **derivative copy**; the original file's bytes are never touched.
4. Marking a document privileged captures a privilege type and a short basis for a future log.
5. Producibility authority is a **per-user permission**, held by Patrick and Erin, managed on the admin Users page like any other access. Other staff can stage a recommendation but cannot set the mark.
6. A running exhibit list (number, name, type, source, date) is maintained as data, ready for a later PDF export template.

## 3. Non-Goals

- **Production assembly and Bates.** Selecting the documents a request covers, numbering them into one continuous Bates file, and generating the served privilege log are a later PRD. No `productions` tables, no Bates sequence, no served-log file here.
- **Email-attachment handling.** `.eml` is one document. Attachments are not yet placed in the matter folder; that is a separate PRD, before the wiki.
- **The wiki / corpus / retrieval.** Its own later session. No seam flag, no hook in this PRD.
- **Reusing `family_discovery_meta`** for the producibility mark. Explicitly rejected.
- **Audit trail** (who viewed/produced what). Columns/events reserved, feature off; Patrick is iterating and an audit would get in the way now.
- **Exhibit-list PDF export template.** The data is captured; the template is deferred with no migration cost.
- **Redaction / produce-redacted.** Out of scope.
- **Numbering opposing-produced documents as our hearing exhibits.** This pass numbers only documents *we* mark discoverable (our side's production). See Open Questions.
- **Trial page / whisper objection capture.** Future.

## 4. User Stories

- As a reviewing attorney, I open a document and mark it discoverable or privileged, so the firm has a per-document producibility record.
- As a reviewing attorney, when I mark a document discoverable it receives its frozen exhibit number automatically, so our exhibits are numbered from day one and never renumbered at hearing.
- As a reviewing attorney, when I mark a document privileged I record a type and a short basis, so our privilege assertions are defensible later.
- As the attorney, the exhibit sticker rides on a derivative while the original stays untouched, so authenticity is preserved.
- As a receptionist or new staff member, I stage a producibility recommendation, so Patrick or Erin can confirm it, without my being able to set the mark myself.
- As an admin, I grant or revoke producibility authority per user on the Users page, so the power stays with the people I choose.

## 5. Requirements

### P0 — Must have

**R1. The producibility mark (schema on `documents`).**
- Add columns to `documents`: `producibility` varchar(16) NOT NULL DEFAULT `'unreviewed'` CHECK in (`unreviewed`,`discoverable`,`privileged`); `privilege_type` varchar(64) NULL; `privilege_basis` text NULL; `exhibit_number` varchar(16) NULL (frozen display value, e.g. `5` or `C`); `exhibit_ordinal` integer NULL; `exhibit_assigned_at` timestamptz NULL; `exhibit_file_ref` text NULL (absolute path to the stamped derivative); `producibility_decided_by` uuid NULL FK `staff(id)`; `producibility_decided_at` timestamptz NULL.
- Consistency (enforce with a CHECK / partial constraint): when `producibility='discoverable'` then `exhibit_number`, `exhibit_ordinal`, `exhibit_assigned_at` are NOT NULL and `privilege_*` are NULL; when `producibility='privileged'` then `privilege_type` and `privilege_basis` are NOT NULL and `exhibit_*` are NULL; when `unreviewed` all of both groups are NULL.
- Given a document, When it is created or first seen, Then `producibility='unreviewed'` and it is markable.
- Given the migration runs, Then it is preceded by a `pg_dump` snapshot, and the nightly `doc-tender/writeback.py` still upserts `family_discovery_meta` without error (dry-run against dev DB and confirm).

**R2. Per-user producibility permission (managed on the Users page).**
- Add `staff.can_set_producibility` boolean NOT NULL DEFAULT false.
- Surface it as a toggle in `FirmUsersPanel.tsx` on `/settings/users`, written through `PATCH /api/settings/users/[id]` (add the field to the accepted set and the dynamic `UPDATE staff SET ...`), admin-only, reusing the existing self-lockout guard style.
- Ships default false; Patrick sets Patrick and Erin on via the Users page after deploy (a one-line convenience seed of those two is optional, not the mechanism).
- Given a non-admin user, When they open `/settings/users`, Then they cannot change the toggle (page is `requireAdminSession`).
- Given a staff member with `can_set_producibility=false`, When they open a document, Then the mark control is disabled and only the recommend path (R7) is available.
- **Auth reserved decision:** per-user grant vs a firm-wide role scope. Per-user is specified because "Patrick and Erin only" cannot be expressed as a role scope if Erin is not an attorney. CC stops and confirms with Patrick before building if recon suggests otherwise.

**R3. Exhibit auto-assignment on discoverable (frozen, mark-order).**
- Side is derived from `matters.client_position`: `petitioner`/`plaintiff` → numerals, `respondent`/`defendant` → letters.
- Per-matter monotonic counter: add `matters.exhibit_next_ordinal` integer NOT NULL DEFAULT 1 (recommended) and read-and-increment it transactionally on assignment; write `exhibit_ordinal`, render `exhibit_number` from `(side, ordinal)`, set `exhibit_assigned_at`. Numbers are never reused and never reordered; un-marking retires a number (gap), it does not roll the counter back.
- Rendering is a pure function: numerals `1,2,3…`; letters bijective base-26 `A..Z,AA,AB…`. Unit-tested including the Z→AA rollover.
- Given a matter whose `client_position` is NULL when a document is first marked discoverable, When the mark is attempted, Then assignment is blocked and the user is prompted to set the matter's side (written to `matters.client_position`); the system does not guess.
- Given two documents marked discoverable in sequence, Then they receive consecutive ordinals; re-marking or un-marking never re-issues or shifts an assigned number; concurrent marks do not collide (assignment is transactional).

**R4. Exhibit-stamped derivative.**
- On assignment, generate a stamped copy and store its absolute path in `exhibit_file_ref`; `documents.file_ref` (the source) is never modified.
- Paper-renderable inputs get a visible sticker, bottom-right of page 1, default text `EXHIBIT {number}` (wording trivially adjustable): pdf stamped in place via `pdf-lib` `PDFDocument.load`; docx converted first via `convert-to-pdf.ts` then stamped; image embedded into a one-page pdf via pdf-lib then stamped.
- Native audio/video/`.eml` cannot be stamped in-page: the derivative is a copy whose filename carries the exhibit number, and the source is left as-is.
- The stamped derivative is written with `ensureMatterFolder(internalNumber)` + `reserveClientUploadPath` and is **not** inserted as a new `documents` row.
- Given a stamped pdf, When opened, Then the exhibit label is visible bottom-right of page 1 and the original file's sha256 is unchanged. Given a native mp4 exhibit, Then the derivative filename contains the exhibit number.

**R5. Privilege capture.**
- Marking a document privileged requires `privilege_type` and `privilege_basis`. No log file is generated here; this is the data a later production step will render into a served log.
- Given a privileged mark submitted without a basis, Then it is rejected with a clear message and nothing is written.

**R6. Mark UI on the staff surface.**
- Add a "Producibility" control to the document metadata edit surface (mirror `DocEditPopover.tsx`, opened from `MatterDocsList.tsx`): set Discoverable or Privileged (with type + basis). Setting Discoverable fires R3+R4 atomically; the row shows the assigned exhibit number and a lock/decided-by badge like the label-lock badge.
- The producibility mark is separate from the AI `role`/`phase`/`kind` discovery facets already in the popover; it does not touch them.
- Given a permitted staff member, When they set Discoverable, Then the mark, exhibit number, and stamped derivative are all recorded in one action and visible on refresh.

**R7. Producibility recommendation staging (mirror `document_label_reviews`).**
- New table `producibility_recommendations`: `id` PK, `document_id` FK, `matter_id` FK, `proposed_producibility` varchar(16), `proposed_privilege_type` varchar(64) NULL, `proposed_privilege_basis` text NULL, `status` varchar(16) DEFAULT `'pending'` CHECK (`pending`,`resolved`,`dismissed`), `created_by` uuid FK staff, `decided_by` uuid FK staff NULL, `decided_at` timestamptz NULL, `created_at` timestamptz DEFAULT now(). Partial unique index: one `pending` per document.
- Non-permitted staff create a pending recommendation; a permitted staff member accepts (applies to `documents`, firing R3/R4 if discoverable) or dismisses. Reuse the `/labels/review` resolve shape (`FOR UPDATE`, apply, mark resolved/dismissed, stamp `decided_by`/`decided_at`).
- Given a receptionist, Then they can create exactly one pending recommendation per document; on accept the values are written and exhibit assignment fires if discoverable; on dismiss nothing is written.

**R8. Exhibit list (data view).**
- A per-matter list of discoverable documents showing exhibit number, document name (`canonical_name`/`display_name`), doc type (`doc_type_slug`), source (document id / file), and document date. No PDF export in this pass.
- Given a matter with three discoverable documents, Then the list shows three rows ordered by `exhibit_ordinal`, each with a correctly rendered number/letter. (Recon: confirm the authoritative document-date field, e.g. `executed_at` vs a doc-tender date.)

### P1 — Nice to have (not this build)

- Bulk producibility marking (mark many documents in one pass).
- A matter-level producibility dashboard: counts by state and an unreviewed queue.
- Regenerate a stamped derivative if the sticker template changes (exhibit number unchanged).
- A `producibility_set` event slug written on each decision, once the audit surface is wanted.

### P2 — Future (noted, not built)

- **Production assembly + Bates + served privilege log** (the next discovery PRD). Design-for only: nothing here blocks it; it will read `producibility`, `privilege_type`, `privilege_basis`, and select per request.
- **Audit trail.** Reserve the ability to add events/columns; feature off.
- **Row-level frozen privilege-log/production snapshots** for immutability. Later.

## 6. Success Metrics

- Every document marked discoverable in a test matter has a frozen, unique, correctly formatted exhibit number (target 100%).
- No exhibit number is ever reused or reordered across mark/un-mark cycles (negative test, must hold).
- The original file's sha256 is identical before and after stamping (must hold on every stamp).
- A staff member without `can_set_producibility` cannot change a mark and can only recommend (must hold).
- Every privileged mark carries a type and basis (100%).

## 7. Open Questions

- Confirm that exhibit numbers should attach only to documents we mark discoverable (our production), and that numbering opposing-produced documents as our hearing exhibits is genuinely out of this pass. (Default in this PRD: out.)

## 8. NLF Hand-off Contract

- **Standing constraints (cited, not restated):** `GIT-AND-ROLLBACK-POLICY.md`. This is a live-DB, live-app change: `pg_dump` snapshot before the `documents` / `matters` / `staff` migrations and before creating `producibility_recommendations`; tag the Docker/PM2 build before rebuild; explicit-path commits only, no `git add -A`; Rule 7 close unconditional. After `npm run build`, `pm2 restart nlf-unified`. Never `localhost`; use `127.0.0.1`. DB is `nolan_pms_v3`. VoiceForge for any UI copy: no em dashes, no double hyphens, semicolons fine.
- **Recon gate (mandatory, before code):** confirm the live columns of `documents`, `matters`, `staff` and diff against R1/R2/R3; confirm the `PATCH /api/documents/[id]` auth guard and the `resolveLabelReview` decided-by pattern to mirror; confirm `matters.client_position` domain seeds the side; confirm `ensureMatterFolder`/`reserveClientUploadPath` write convention and that `pdf-lib` load-and-stamp works on a real matter pdf; confirm `FirmUsersPanel` + `PATCH /api/settings/users/[id]` is the right toggle home; prove the migration does not break `doc-tender/writeback.py`. Produce the recon report; stop only on a divergence from this PRD or a reserved decision.
- **Reserved decisions (CC stops, does not default):** the `documents`/`matters`/`staff` schema changes and the new `producibility_recommendations` table (specified above, approved as written, recon confirms names); the per-user vs firm-wide **auth** model for `can_set_producibility` (per-user specified; confirm with Patrick); any new public surface (there is none intended). Producibility, exhibit, and privilege are money/audit-adjacent: default nothing here.
- **Reporter agent:** continuous build log at `nolan-pms-unified/build-log-discovery-doc-handling.md`; every file, schema decision, and default taken.
- **Oppositional QC (Playwright, every stage goal, not self-certified):** prove each acceptance criterion with evidence — mark writes the record with decided-by/at; discoverable fires a frozen number; un-mark leaves a gap and never re-issues; concurrent marks do not collide; NULL `client_position` blocks and prompts; stamp is visible bottom-right p1 and source sha256 unchanged; native exhibit filename carries the number; non-permitted staff control disabled and recommend-only; recommendation accept applies + fires exhibit, dismiss writes nothing; privileged requires basis; exhibit list renders numerals and letters correctly including Z→AA. Report at `nolan-pms-unified/qc-discovery-doc-handling-stage-N.md`. Clean QC auto-proceeds; non-clean stops.
- **Suggested staging:** (1) schema migrations behind a snapshot + writeback dry-run; (2) per-user permission + Users toggle; (3) mark UI + exhibit assignment + render function with unit tests; (4) stamped-derivative generation; (5) recommendation staging; (6) exhibit list view. QC at each.
