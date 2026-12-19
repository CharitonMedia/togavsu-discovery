# Discovery module specification

Module id `discovery`, repository CharitonMedia/togavsu-discovery. This is this module's part of the Togavsu modules PRD, batch 2, approved by Patrick on 2026-11-16, copied unchanged. The full PRD is on this repository's `reference` branch. Where this file and any other source differ, this file wins.

## 8. Discovery (discovery)

### 8.1 Purpose

Handles written discovery on a matter: requests served on the firm's client, the client's answers, firm review, objections, privilege, the served response, and answers received from the other side with their analysis. It also handles producibility, exhibit numbers and production sets. It follows the RogsRFP approach Patrick used, which started from a document already on the matter.

### 8.2 Kept from Unified

- **Start from a document on the matter.** A Discovery action on a PDF, DOC or DOCX file asks Requests received or Answers received and links the file. Nothing is copied.
- **Parse from Doc Tender's Markdown copy.** Doc Tender already makes a Markdown copy of every file, with OCR, so the module reads that rendition instead of running its own OCR or vision pass.
- **Definitions and instructions** extracted by rule, with Unified's Stage 7 fix so a blank line never cuts a section short.
- **Metadata:** title, type (interrogatories, requests for production, requests for admission, or mixed), serving party, date served, and the response deadline from a rule setting (Missouri default: served plus 30 days). Staff can correct the type, and reprocessing never overwrites the correction.
- **Questions,** per item: number, exact text, plain-language version, type, objection flags limited to the library's keys, sub-parts, answer type and a validation hint built from the document's definitions and instructions. Requests for admission are split into items too, which Unified didn't do.
- **Check on every client save:** every element the question calls for, for every item, and the document's own definitions applied literally. The result is pass, needs attention, fail or unchecked, with a plain message and one "Missing:" line. It never blocks. A checker error shows unchecked, never pass. A result is written only if the answer hasn't changed since the check.
- **The client flow:** approve, share, the client signs in by the portal's sign-in link, answers with uploads per question, saves on blur, on Next and Back and on leaving the page, history on every change, submit locks and notifies, and Supplement after the response is served.
- **The review flow:** notes, come back to this, the objection picker (library text into an editable box), privilege claim, versioned firm answer apart from the client's answer, Firm review done, then Attorney approved.
- **Matter flags,** computed and never stored: "Client completed: review", "Firm reviewed: attorney review", "Client supplement: review". The role names are labels from settings, not people's names.
- **The response export:** DOCX in US Letter with the caption, each question with the latest firm answer or else the client's, objection text then "Subject to and without waiving the foregoing objection, [role] states:", the signature block and certificate of service; Supplemental Answers the same way; upload-only answers list the documents produced. The party role comes from the matter's client position, asked once if missing.
- **Answers received,** each pass on its own and saved as it finishes: split by rule, inventory (answered, objected, blank), people (including organizations, which Unified dropped), sufficiency, consistency, candor (labeled internal and never in an outgoing document), and the admissions pass from the original intake-v1 tool, which Unified lost.
- **Outputs from answers received:** the report filed to the matter, a motion to compel (Count I blank or deficient answers, Count II one section per objection), and a Golden Rule letter addressed to the opposing counsel party.
- **Producibility and exhibits:** unreviewed, discoverable or privileged per file; exhibit numbers as numerals for petitioner or plaintiff and letters (A to Z, then AA) for respondent or defendant; an unknown side asks and never guesses; numbers frozen and never reused; the stamp goes on a derivative copy and the original stays untouched; a per-user permission to mark, with recommendations from everyone else.

### 8.3 Fixes over Unified

- **One privilege record.** Per-question privilege claims, file privilege marks and the served privilege log all read and write one table.
- **The privilege log takes the next exhibit number** for the matter's side, never a hard-coded "Exhibit A".
- **Client answer uploads** come in unreviewed and can be marked producible and numbered like any file.
- **Production sets:** pick discoverable files, Bates-stamp derivative PDFs with a prefix and start number from settings, and serve the privilege log beside them.
- **Templates are firm data.** The response, motion and letter templates are module library files the firm adds and edits, with no firm identity baked in. The module ships no legal templates; the setup checklist asks the firm for each one.
- **The client form PDF wraps text,** because the module renders it through the core's conversion instead of drawing it by hand.

### 8.4 Screens

- **Matter tab Discovery:** sets with status and flags, the set page (instructions, definitions, questions with plain text, flags, hints; split and merge with 5a, 5b and "3 to 5" numbering), the review panel with history and word diff, the answers received view with one tab per pass, Exhibits, Productions and Privilege log.
- **Matter action** Start discovery from file; matter header flag; matters list flag.
- **Home tab Discovery:** every open set across matters the viewer can see, by deadline.
- **Admin:** objection library (key, label, text with {{party}} and {{request_noun}}), response templates, deadline rule, Bates settings, who may mark producibility.
- **Client pages:** the answer flow and review page through client-portal's slot.
- **Widget:** Discovery due in the next 14 days.

### 8.5 Behavior

- **Processing runs in the background** as service calls (CORE-30 renditions), one pass at a time, each saved when it finishes. A pass that fails shows its name and Retry, and the others stand.
- **The orchestrator follows the RogsRFP pattern:** narrow passes, one competence each, per-question passes in chunks of a setting's size (15).
- **AI tasks:** discovery.metadata, discovery.questions, discovery.validate, discovery.inventory, discovery.people, discovery.sufficiency, discovery.consistency, discovery.candor, discovery.admissions. Each goes through createAiCall, so the firm picks the model per task in the core's AI settings.
- **Deadlines.** The response deadline is a core deadline on the matter, with the set linked, so it shows on the core calendar.
- **People found** in answers received can be added as contacts with role witness, after the duplicate check.
- **Producibility** is an extension of core files in mod_discovery. Exhibit counters live per matter in mod_discovery.
- **Exports** are DOCX built in the module and published as core files with status draft; staff see them as attorneys do, unless the firm's admin has set a restriction. Make final PDF uses the core conversion.

### 8.6 Data

Schema mod_discovery: sets (source file id, type and override, status, metadata, approval stamps), set_texts (definitions, instructions), questions, answer_history, firm_answers, supplements, privilege_entries, objections, people_found (contact id once added), analyses (per pass), file_producibility (extension of file), exhibit_counters (extension of matter), exhibit_assignments, recommendations, productions, production_items, templates (library file ids), received_events. Published views exhibits (file, matter, exhibit number, producibility) under views:discovery.exhibits:read and privilege_log under views:discovery.privilege_log:read.

### 8.7 Permissions, events and settings

- **Required scopes:** matters:read, contacts:read, files:read, files:write, doc_tender:read, deadlines:read, deadlines:write, notifications:write, events:read, events:write, settings:read, ai:use.
- **Optional:** contacts:write (add witness), editor:run (final PDF), client_access:read.
- **Events:** subscribes to file.updated, file.trashed, doc_tender.category_updated; writes discovery.set_started, discovery.shared, discovery.client_submitted, discovery.firm_reviewed, discovery.attorney_approved, discovery.served, discovery.exhibit_assigned, discovery.production_served.
- **Settings:** response days (30), deadline rule text, chunk size (15), upload size (100 MB), Bates prefix and start, role labels, who may mark producibility, and the notify list for client submissions.

### 8.8 Acceptance

MOD-DSC-01 The package installs with its scopes and creates mod_discovery with every table and view.

MOD-DSC-02 Starting from a fixture set of interrogatories reads its Markdown rendition and produces every question with number, exact text, plain text, type and hint, matching the fixture's answer key within the error count Unified's Stage 7 comparison set.

MOD-DSC-03 Definitions with blank lines between items are all extracted.

MOD-DSC-04 A requests for admission fixture splits into its items.

MOD-DSC-05 A type correction survives reprocessing.

MOD-DSC-06 A short client answer gets needs attention with a "Missing:" line and the client can still go on; a checker failure shows unchecked.

MOD-DSC-07 Every client save that changes text writes one history row; an unchanged save writes none.

MOD-DSC-08 Submit locks the answers, notifies the list, and raises the flag; Firm review done and Attorney approved move the flag and clear it.

MOD-DSC-09 The export puts the firm answer over the client's, the objection text before the subject-to line, and the matter's party role; a missing client position asks once.

MOD-DSC-10 Answers received runs every pass, saves each as it ends, and a failed pass shows Retry while the others stand.

MOD-DSC-11 The admissions pass lists the fixture's planted admission; the people pass lists the fixture's organization.

MOD-DSC-12 Candor output never appears in the report, motion or letter.

MOD-DSC-13 Exhibits for a respondent are letters and for a petitioner numerals; an unknown side asks; un-marking leaves a gap and the number is never reused.

MOD-DSC-14 The stamp lands on a derivative and the original file's bytes are unchanged.

MOD-DSC-15 The privilege log takes the next exhibit number on a respondent matter with exhibits A to C already used.

MOD-DSC-16 A production set Bates-stamps its files in order with the prefix and serves the privilege log beside them.

MOD-DSC-17 A user without the producibility permission makes a recommendation; accepting it applies the mark in one write.

MOD-DSC-18 The response deadline appears as a core deadline on the matter.

MOD-DSC-19 Every screen action has an agent endpoint.


---

The shared rules below apply to every batch 2 module.

## 2. Fixed decisions

- **Order.** Batch 1's module API update (CORE-01 to CORE-29) lands first. Then module API update 2 (CORE-30 onward) and the opening invoice import ship as one signed core update. The marketplace listing work builds beside it. Then the nine modules build in parallel. Section 18 has the order.
- **Marketplace modules, not core.** Each module is its own signed package and container image under every rule in core PRD sections 9 and 9.9. The core installs and runs with none of them.
- **One repo per module.** Each module lives in its own repo, CharitonMedia/togavsu-{id}: togavsu-intake, togavsu-discovery, togavsu-phone, togavsu-phone-zoom, togavsu-phone-google, togavsu-workflows, togavsu-google-notebooklm, togavsu-matter-wiki and togavsu-mo-estate-planning. Images publish to ghcr.io/charitonmedia/togavsu-{id}. Each repo copies the layout and CI of the batch 1 module repos.
- **Public kit only.** Every module is built only from the public kit (pkg/modulekit, cmd/togavsu-module, pkg/modulekit/coretest), the public API and the docs, the same way an outside author would build one. This batch tests the module system for future contributors as much as it ships features. A gap a module hits goes into docs/modules/CONTRIBUTOR-GAPS.md and gets fixed in the core, never worked around inside the module.
- **Author and version.** Author Chariton Media for all nine. Each starts at 1.0.0.
- **Price and license.** Eight modules are free under "Same as Togavsu", the core's source-available license. mo-estate-planning is $150 a month per firm under a Chariton Media commercial license, and its repo is private. Chariton Media sells, bills and licenses it outside Togavsu (section 15.5). The listing shows the price as the provider's information, and the author can change it (section 17), because Patrick said the fee is subject to change.
- **Self-contained.** No module reads core tables. Each has its own schema, mod_{id} with hyphens as underscores, links to core records by id with ON DELETE RESTRICT, and copies no core record. Every file is a core file record. Modules reach each other only through core-brokered service contracts (CORE-31), never by calling another module's address.
- **Access comes from the core.** Walls, roles and any restriction the firm's admin sets are decided in the core's service layer for every module call. Staff have the same access as attorneys; only admins change settings, users, roles and access. A service call runs as the module's service principal, which sits outside every wall: a walled matter's records are left out of its lists and not_found on its gets.
- **No restarts.** Installing, configuring, updating, disabling and removing a module never restarts the core.
- **Endpoints for agents.** Every action on a module screen is also a JSON endpoint under /m/{id}/api/, authenticated by a context token from POST /api/v1/modules/{id}/context-tokens. Each module serves /m/{id}/api/openapi.json and lists its endpoints in its help guide.
- **Every tunable is a setting.** Any value a firm might change is a module setting, checked by settings.CheckModule. Limits an outside service fixes stay constants.
- **Credentials at runtime only.** Zoom, Google, NotebookLM connector and AI keys are entered by the firm admin, or for the marketplace by its operator, at runtime. Secrets sit in the core's sealed secret store or as secret settings, never in a module table, log or response. The build creates no service credential and never uses client data.
- **Outside services are faked in every test.** No test, CI job or default setting reaches Zoom, Google, NotebookLM, a payment service or an AI provider.
- **AI goes through the core.** Every model call is a createAiCall with a task the manifest declares in ai_tasks. The module never holds a provider key, and the core's router, wall check and call log apply.
- **Time.** Every stored time is timestamptz. Provider timestamps pass through as ISO strings. Date-only values stay dates. "Today" is computed in the firm's time zone. Unified's naive-timestamp bug is the reason.
- **Release stays private.** Images and packages stay private, and no listing goes public, until Patrick says so. The build tests against a local marketplace.

## 5. Shared module rules

Every rule in batch 1 PRD section 5 holds: manifest, data, access, events, help and agent endpoints. These change or add:

- **Code.** Go standard library and the kit's dependencies, server-rendered HTMX pages, a Dockerfile on a distroless runtime, and serve and package subcommands. mo-estate-planning is the one exception, in section 16.
- **Repos.** Each lane writes only its own repo. A lane that needs a core change files it in CONTRIBUTOR-GAPS.md through the module-core lane; it never edits the core repo.
- **CI.** Each repo runs gofmt, go vet, go test -race against a Postgres 17 service, togavsu-module check -installable -strict package, and a docker build, as the batch 1 repos do. Each also gets a release workflow (section 17.5).
- **Contracts.** A consumer works when no provider is linked and says so on screen, in plain words naming what to install.
- **Client screens.** A module's client pages come through client-portal's client page slots (batch 1). A module with client screens works without client-portal installed, and shows staff "Client portal not installed" where a share would go.
- **Synthetic data.** Every acceptance test uses batch 1's fixture firm: Example Law LLC, attorney Jordan Testwell (bar MO 00001), matter 2026-0001 Sample v. Placeholder, client Avery Sample, opposing party Riley Placeholder, county Testcounty. Discovery fixtures come from the fictitious set in Unified's docs/model-comparison/fixtures. No real client document is ever a fixture.

### 18.3 Tests

Every module has unit tests and one Postgres acceptance suite built on pkg/modulekit/coretest, which builds and signs the package with a generated test key, installs it on the composed core, approves its scopes, and drives every MOD criterion with users of every role, a walled matter, and context and agent tokens. Failure paths are part of each criterion. Outside services are fakes and local test servers only, and test helpers refuse any other host.

### 18.4 Review gate

Every PR gets the Codex checkpoint at its exact base and head SHAs; a missing, failed or stale review blocks the merge. Review-bot comments are fixed by the lane, not passed to Patrick. Fix passes: limit passes to fix the same issue to 3, then raise it with Patrick. When automation stops for any reason, the build controller emails Patrick at the stall-alert address naming the issue, the attempts and what's blocking, and work that doesn't depend on it keeps going.

