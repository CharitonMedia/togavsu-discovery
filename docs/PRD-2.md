# Discovery 2: the working screens

Approved by Patrick on 2026-12-18. This PRD covers the second build of the Discovery module. Where it differs from
docs/SPEC.md, this file wins. Everything in SPEC.md that this file doesn't change still holds, including every
MOD-DSC acceptance criterion.

The backend from build 1 stays: about 55 endpoints for sets, parsing, client answers and the answer check,
history, firm answers, review, privilege, the objection library, response DOCX, supplements, the answers received
passes, motion, Golden Rule letter, exhibits, Bates productions and the privilege log. What's missing is the
screens. Today the start page asks for a raw file id, the client page has no answer box or upload, and there are no
review, exhibit, production, privilege or admin screens. Build 2 gives every one of those a finished screen and adds
the features below.

## 1. The bar for every screen

A paralegal who has never seen the module should be able to start a set, send it to the client and see what's
still out without training. A client on a phone should be able to answer a request, attach three bank statements
and see what's left without calling the office.

- **Layout.** Left navigation inside the module frame, cards for each set and request, a sticky header on long
  pages, generous spacing, and one primary action per card.
- **Status colors.** One set used everywhere: gray for not started, blue for in progress, amber for needs
  attention, green for done, red for overdue. Color is never the only signal; every status also has a word.
- **Type.** System sans for screens (Inter, then the platform sans), the serif kept for printed output. Body text
  16px on screens, 18px default on client pages, with an A- / A+ control the client can change.
- **Plain words.** No jargon on client pages. Firm pages can use legal terms. Every button says what it does.
- **Phone first on client pages.** Every client screen works one-handed on a 375px wide phone.
- **Per-person layouts.** Every screen uses the core's per-person layout system (the layout editor being added to
  the core and the module kit now). Discovery declares its panels so each person can hide, move and resize them.
- **Agents.** Every action on every screen is also a JSON endpoint under /m/discovery/api/ and in openapi.json.
- **Access.** Staff and attorneys have the same access. Only settings, access and roles are admin-only. No
  attorney-only defaults anywhere in the module.
- **Words.** Every word a person reads follows the writing rules in AGENTS.md.

## 2. Where discovery lives in the matter

Discovery has no matter list and no separate matter page. The matter screen belongs to the core.

- **Info bar.** A matter panel (manifest matter_items, kind panel) shows one line across the top of the matter:
  open sets with a progress bar each (client items answered out of total), the next deadline (red with the word
  Overdue when past), and flags (Client completed: review, Firm reviewed: attorney review, Client supplement:
  review).
- **ROGs / RFP button.** The info bar ends with a ROGs / RFP button that opens a menu: Interrogatories, Requests
  for production, Requests for admission, Mixed, Answers received, then every firm checklist (section 9), then
  Open discovery.
- **Starting a set.** Staff select the served document in the core Documents view and press ROGs / RFP there
  (a file action, core change C1). Until C1 ships, the menu opens a picker of the matter's documents, newest first,
  with the ones Doc Tender tagged as discovery at the top. Nobody types a file id.
- **Automatic parse.** When a matter file is tagged discovery by Doc Tender (doc_tender.category_updated), the
  module starts a set in Parsed, waiting for review status and tells the notify list. Staff confirm the type or
  delete the set. A file never starts two sets.

## 3. Deadlines

- **Received date** comes from the upload date of the served file in the firm's time zone.
- **Service check.** Once the parse finds the certificate of service, the module compares its date and method
  with the received date. If they differ, the set shows both and asks staff to pick one, with the deadline for
  each.
- **Settings** (firm settings, all changeable): response days (30), extra days for mail service (3), client lead
  days (5, so the client is due 25 days out on a 30-day response).
- **Firm deadline** is a core deadline on the matter with the set linked (MOD-DSC-18). **Client deadline** is a
  second core deadline, labeled for the client.
- **Override.** Staff can change either date on the set; the module records who and when and keeps the
  calculated date beside it.
- **Overdue.** A deadline past today in the firm's time zone shows red with the word Overdue, on the info bar,
  the set page, the Home tab and the widget.
- **No objections needed.** A switch on the set for requests where the firm already agreed to answer without
  objections. When on, the objection picker is hidden and the export has no objection text.

## 4. The set page (firm side)

One page per set with a sticky header and tabs.

- **Header:** title, type, serving party, received date, firm due date, client due date, request counts by type,
  client progress bar, and the next action button (Send to client, Review answers, Make the response, Serve).
- **Requests tab:** every request as a card with the number, the full text as served, the plain-language
  version, sub-parts, type, hint and the answer check result. Requests are never edited; the client sees the
  full question as served. Split and merge keep build 1's 5a, 5b and "3 to 5" numbering. No date-range field;
  the answer check decides whether an answer covers the period the request asks for.
- **Instructions and definitions:** in a side panel that stays open while scrolling.
- **Set actions,** in order, each a button with an endpoint:
  1. **Send to client** after firm review of the requests. Opens the client link panel (section 5).
  2. **Firm review:** staff notes, come back to this, objection picker, privilege claims, the firm answer with
     versions and word diff, then Firm review done and Attorney approved. Anyone on staff can press either.
  3. **Response:** builds the DOCX into the matter as a working copy and opens it in the core editor. When the
     working copy changes (file.updated), the module reads the answers back into the firm answers with history,
     marked as edited in the document. Make final PDF uses the core conversion.
  4. **Import prior responses and supplements:** upload or pick a DOCX or PDF of an earlier response. The module
     matches answers to requests by number and loads them as firm answers with history, and highlights each
     answer that differs from what's on file.
  5. **Production:** the produced list per request, producibility, exhibits, Bates sets and the privilege log
     (section 7).
  6. **Answers received** (for sets served by the other side's answers): section 8.
  7. **Deficiency list, Golden Rule letter, motion to compel:** section 8.

## 5. Sending to the client

- **Client link panel:** the client's portal sign-in link with its expiry, Copy, Regenerate (new link, old one
  stops), Revoke, and the last time the client opened it. Uses the core portal link API with a discovery link
  kind (core change C2).
- **Outstanding items notice:** one button sends the client a list of what's still open with the link, by email
  through the core and by text through the texting module (sms.send.v1, kind reminder). The text respects
  texting's consent, opt-out and quiet hours.
- **Reminders:** a firm setting picks the reminder days before the client due date (default 7, 3 and 1) and the
  channels (email, text or both). Each reminder lists only what's still open. Staff can turn reminders off on a
  set.
- **Without client-portal or texting installed,** the panel says so in plain words and names what to install.

## 6. The client side (in the client portal)

The client answers through the client portal, beside document completion. Every screen works on a phone.

- **Overview:** progress by set and type with overdue badges, and "N items still need a response" chips that jump
  to each item.
- **Each request:** the plain-language version on top, the full request as served below it (always visible), the
  answer box, Not applicable (with a reason box), several uploads per request with drag and drop and the phone
  camera, the answer check message and its Missing: line in plain words, and an Ask your attorney button.
- **Autosave** through the kit's autosave on blur, Next, Back and leaving the page, with a saved time shown.
- **Text size** control (A- / A+), remembered per client.
- **Instructions** in a panel the client can open from any request.
- **Objected requests** lock and show the reason in plain words.
- **Produced documents** listed by request with the time each was uploaded, so nothing is sent twice.
- **Submit** locks the answers (MOD-DSC-08), then shows a receipt the client can print: every request, the
  answer, the files and the time.
- **Supplement** after the response is served, as in build 1.

## 7. Production, exhibits and privilege

- **Produced list per request:** every file uploaded for the request, its producibility, exhibit number and the
  production set it went out in.
- **Producibility, exhibits, productions and the privilege log** get full screens over build 1's endpoints.
- **Redaction before production:** staff mark a file Needs redaction, redact it in the togavsu-pdf module, save the
  result as a new file on the matter and choose that file in Discovery as the redacted copy. Productions and exhibit
  stamps use the copy, and refuse a marked file that has none.

## 8. Answers received

- One tab per pass (inventory, people, sufficiency, consistency, candor, admissions), each with its status and
  Retry (MOD-DSC-10). Candor is marked internal on screen and never goes into an outgoing document.
- **Deficiency list:** every blank, deficient or objected answer with the reason, filterable, printable and
  exportable to DOCX for trial prep.
- **Golden Rule letter and motion to compel:** built from the firm's templates (section 10). If the firm hasn't
  loaded one, the button says which template to add on the setup checklist.

## 9. Firm checklists

- Firms add their checklists by dropping a .txt or .ts file into the admin screen. A .txt file is one item per
  line, with a title on the first line. A .ts file exports a checklist object (title and items, each with text and
  an optional plain-language version). The module reads it as data and never runs it.
- Staff put any checklist on a matter from the ROGs / RFP menu. It becomes a set of type checklist, sent to the
  client and answered like served requests, with uploads, Not applicable and the answer check.

## 10. Setup checklist

An admin screen the firm works through once, so nothing is missing on a filing deadline. Each line shows Done or
To do with a button to finish it.

- Firm block (name, address, phone, email, bar numbers).
- Caption builder: built from matter data (court, county, case number, parties and their roles), with a preview.
  Templates use it through a {{caption}} merge field.
- Templates, each an empty slot the firm fills by uploading a DOCX: entry of appearance, notice of hearing,
  continuance, motion to compel, Golden Rule letter, responses, supplemental responses, privilege log.
  **No template ships with the module.** Build 1's Missouri motion to compel template is removed. The screen lists
  the merge fields each template can use.
- Objection library, deadline settings, reminder settings, firm checklists, notice recipients.

## 11. Local rules

- Admins upload a court's local rules (PDF, DOCX or text) and name the court. Doc Tender's Markdown copy is
  parsed into numbered rules with headings through a new AI task, discovery.local_rules, and stored by court.
- The set page and the deadline panel show a Local rules panel for the matter's court: the rules that mention
  discovery, deadlines, motions to compel or meet and confer first, then the rest, searchable.
- The rules are a reference for the attorney. The module never changes a deadline, a template or a document
  because of a local rule.

## 12. Home tab and Q&A

- **Home tab:** every open set across matters the viewer can see, by next deadline, with progress bars and
  Overdue in red.
- **Q&A inbox:** client questions from Ask your attorney, grouped by matter and set, with Reply (the client sees
  it on the request), Mark done and Print. New questions notify the set's notify list.
- **Widget:** Discovery due in the next 14 days, with Overdue first.

## 13. Core changes

- **C1 file action:** a manifest file_items entry that adds a module action to a file in the core Documents view
  and opens the module page with the file id.
- **C2 portal link kind:** CORE-42 portal links for a module-registered kind, so discovery can get and regenerate
  a client link for a set, and texting can put it in a text.
- **C3 per-person layouts:** built by the core layout work now under way; discovery adopts it when it merges.
- **C4** (a pdf.redact.v1 contract) was dropped: staff choose the redacted copy in Discovery (section 7).

Each is filed in the core's CONTRIBUTOR-GAPS.md. The module ships the fallback described above until the core
change merges, and lists the waiting parts in package/pending.yaml.

## 14. Build slices

| Slice | Repo | Depends on |
| --- | --- | --- |
| F foundation: design system, page shell, route and migration layout, GitHub CI | discovery | none |
| C1 file action, C2 portal link kind, C4 redact contract | togavsu | none |
| A info bar, ROGs / RFP menu, document picker, deadlines | discovery | F |
| B set page and send to client panel | discovery | F |
| D client side | discovery | F |
| E firm review | discovery | F |
| G response working copy, edits back, import prior | discovery | F |
| H production, exhibits, privilege, redaction | discovery | F |
| I answers received, deficiency list, letter, motion | discovery | F |
| J Home tab, Q&A inbox, widget | discovery | F |
| K admin: setup checklist, caption builder, templates, checklists, local rules | discovery | F |
| L reminders by email and text, automatic parse | discovery | A, B |

## 15. Acceptance

Build 1's MOD-DSC-01 to 19 still pass, except that MOD-DSC's shipped Missouri motion template is gone. New:

- MOD-DSC-20 Selecting a document and choosing Interrogatories starts a set without typing an id.
- MOD-DSC-21 The firm and client deadlines follow the response, mail and lead day settings, an override keeps the
  calculated date, and a certificate of service date that differs from the received date asks staff to pick.
- MOD-DSC-22 The info bar shows progress, the next deadline and Overdue in red when past.
- MOD-DSC-23 The client link can be copied, regenerated (old link refused) and revoked.
- MOD-DSC-24 The outstanding items notice lists only open items and goes by email and by text; without texting it
  says so.
- MOD-DSC-25 A client answers Not applicable with a reason, uploads three files to one request, and the receipt
  lists them with times.
- MOD-DSC-26 An objected request is locked on the client side and shows the reason.
- MOD-DSC-27 Ask your attorney creates a Q&A item; Reply shows on the client's request; Mark done clears it.
- MOD-DSC-28 An edit to the response working copy flows back into the firm answer with a history row.
- MOD-DSC-29 Importing a prior response loads answers by number and highlights the ones that differ.
- MOD-DSC-30 A .txt and a .ts checklist load, go on a matter and reach the client; a .ts file is never run.
- MOD-DSC-31 The setup checklist shows every item; no template ships; the motion button names the missing template.
- MOD-DSC-32 Uploaded local rules are stored by court and show on a matching matter's set page.
- MOD-DSC-33 A file tagged discovery starts one set, never two.
- MOD-DSC-34 Staff can do every action an attorney can; only settings, access and roles refuse staff.
- MOD-DSC-35 Every client screen passes at 375px wide with no sideways scroll, and every page passes an
  automated WCAG 2.1 AA check.
- MOD-DSC-36 Every new action has an endpoint in openapi.json.
