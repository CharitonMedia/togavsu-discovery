# Build 2 slices: who owns what

Discovery 2 (docs/PRD-2.md) is built in slices at the same time. This page keeps them
from editing the same lines. Slice F (foundation) built the shared parts; every other
slice works only in the files it owns, plus one-line edits where this page says so.

## Slices, keys and migration numbers

Each slice has a key. Its files, route group and tests are named by that key.

| Slice | Key | Covers | Migration file |
| --- | --- | --- | --- |
| F | foundation | design system, page shell, route groups, CI | 0006 (unused unless F needs one) |
| A | matterbar | info bar, ROGs / RFP menu, document picker, deadlines | 0007 |
| B | setpage | set page, send to client panel | 0008 |
| D | portal | client side in the client portal | 0009 |
| E | review | firm review | 0010 |
| G | response | response working copy, edits back, import prior | 0011 |
| H | production | production, exhibits, privilege, redaction | 0012, 0018 |
| I | received | answers received, deficiency list, letter, motion | 0013 |
| J | hometab | Home tab, Q&A inbox, widget | 0014 |
| K | setup | admin setup checklist, caption builder, templates, checklists, local rules | 0015 |
| L | reminders | reminders by email and text, automatic parse | 0016 |
| K2 | checklists | firm checklists, checklist sets, local rules and their panel (split from K) | 0017 |

A migration is `package/migrations/NNNN_<key>_<what>.sql` with the slice's number. A
slice that needs a second migration asks for the next free number above 0016 before
writing it. Numbers are never reused, and a migration that has shipped never changes.
The package tests count migration files, so adding one edits nothing else.

## Files each slice owns

- `routes_<key>.go`: the slice's route group (see below).
- `<key>.go`, and any `<key>_*.go`: handlers and logic.
- `pages/<key>_*.html`: page templates. Name each template block `<key>-...` or after its
  page so block names never collide.
- `pages/<key>.css` and `pages/<key>.js` if needed. The layout links every embedded
  `pages/*.css` and `pages/*.js` after `style.css` and `app.js`, in name order; nothing
  to register. Keep rules scoped under a class named for the slice (`.matterbar-...`).
- Tests: `<key>_*_test.go` and `acceptance/<key>_*_pg_test.go`.

Build 1's pages and their handlers already sit with their owners:

| Slice | Existing files it owns |
| --- | --- |
| A matterbar | `matterbar.go` (matter tab, start page), `pages/matter.html`, `pages/start.html` |
| B setpage | `setpage.go`, `pages/set.html` |
| D portal | `portal.go`, `pages/client.html` |
| J hometab | `hometab.go` (Home tab, widget), `pages/home.html`, `pages/widget.html` |
| K setup | `setup.go`, `pages/admin.html` |

Shared files belong to F: `ui.go`, `pages_handlers.go`, `web.go`, `routes.go`,
`routes_foundation.go`, `pages/layout.html`, `pages/components.html`, `pages/error.html`,
`pages/style.css`, `pages/app.js`, `fixed.go`. A slice that needs a change there keeps
the change small (one function or one line) and says so in its PR body; a new shared
component goes in the slice's CSS first and moves to `style.css` later.

Build 1's other files (sets.go, answers.go, client.go, exhibits.go and the rest) are
shared too. Change only the functions your slice's feature needs.

## Route groups

Register routes from `routes_<key>.go`, never in the core table in `routes.go`:

```go
func init() { registerRoutes("<key>", (*Server).<key>Routes) }

func (s *Server) <key>Routes() []route { return []route{ /* pages and /api/ endpoints */ } }
```

- `routes()` joins all groups in name order and applies the firm, admin and client
  guards in one place. Set `Admin`, `Client` or `Page` on the route; don't wrap guards.
- Every route under `/api/` that isn't a page is listed in `/api/openapi.json` from its
  `Op`, `Summary`, `Query`, `In` and `Require`. operationIds are unique across all groups,
  and a method and path is registered once (`foundation_routes_test.go` checks both).
- Existing paths and operationIds never change. To change an existing endpoint, edit
  only its handler.
- Page paths the left navigation already knows: `/questions` (J), `/productions`,
  `/exhibits`, `/privilege-log` (H). The item appears once a group registers that path.
  These pages take `matter_id` in the query inside a matter.

## Shared edits that stay one-liners

- `package/togavsu-module.yaml` settings: add yours under your slice's comment line at
  the end of `settings:`. For other lists (matter_items, notifications, emits, ai_tasks,
  help pages), append at the end of the list; when two slices both append, keep both.
- `package/pending.yaml`: append your entries; keep each entry's comment with it.
- Don't bump the version; the release does that.
- `acceptance/install_pg_test.go` lists build 1's tables; check a new table in your slice's
  acceptance test instead.

## Components

Every page uses these. Template blocks are in `pages/components.html` and
`pages/layout.html`; the Go types are in `ui.go`; the classes are in `pages/style.css`.
Blocks that take several values are called with `dict`, for example
`{{template "badge" (dict "Status" "attention" "Word" "Client finished: review")}}`.

### Statuses

One set, always shown with its word: `none` Not started (gray), `progress` In progress
(blue), `attention` Needs attention (amber), `done` Done (green), `overdue` Overdue (red).
In Go: `stNone`, `stProgress`, `stAttention`, `stDone`, `stOverdue`, `statusWord(key)`,
`questionStatus(q)` for a request, `setTone(status, overdue)` for a set's status and
word. In CSS: put `st-<key>` on any element and use `var(--st-fill)`, `--st-ink`,
`--st-tint`, `--st-edge` and `--st-on` (text on the fill).

### Shells (pages/layout.html)

- `head` / `foot`: the firm shell. Left navigation (collapses to a menu across the top
  under 720px), sticky page header, flash message, then the page body.
- `client-head` / `client-foot`: the client shell. No navigation, 18px base type, the A- /
  A+ text size control (kept in localStorage when the frame allows it), one column for
  phones.
- `bare-head` / `bare-foot`: small frames such as the widget.
- `ctx`: the hidden context field every form posts.

Handlers call `s.page(w, r, v, "<template>", pageHead{Title, Subtitle, Nav, Actions}, matter, data)`.
`Nav` names the current navigation item (sets, questions, productions, exhibits,
privilege, setup); leave it empty on client pages and the widget.

### Blocks (pages/components.html)

- `page-head`: sticky header with title, subtitle line and the page's actions.
- `action`: one button from an `action` (`Label`, `Kind` primary, secondary or danger,
  `Href` for a link, or `API`, `Return` and `Fields` for a form that posts to
  `/api/<API>` with the context and CSRF fields). Takes `dict "A" <action> "Ctx" $.Context "CSRF" $.CSRF`.
- `flash`: the `?message=` line after a form comes back.
- `notice`: `dict "Tone" info|done|attention|overdue "Title" "..." "Text" "..."`.
- `badge`: status mark and word, `dict "Status" <key> "Word" <optional word>`.
- `strip`: the request strip from a `strip` (`questionStrip(name, questions, href, overdue, large)`;
  `.Called("Question")` relabels cells for clients). One cell per request, like a row of
  file tabs, with the counts in words above it. Large strips print request numbers.
- `progress`: one bar from a `progressBar{Value, Max, Label}` or `strip.Progress`.
- `deadline`: a `deadline` from `newDeadline("YYYY-MM-DD", s.firmNow(ctx, tok))`; past
  dates read Overdue in red with how long.
- `chips`: `[]chip{Label, Href, Status}`, small links to anchors on the page.
- `tabs`: `dict "Label" "<what the tabs are for>" "Tabs" []tab{Label, Href, Current, Count}`;
  links, so they work without JavaScript.
- `empty`: `empty{Title, Body, Action}` (a link action); says what to do next.
- `side-panel`: `dict "ID" "<id>" "Title" "..." "Sections" []panelSection{Heading, Text}`;
  stays beside the page while it scrolls, and sits above the page under 960px.
- `field` and `field-area`: `dict "ID" "Name" "Label" "Help" "Value" "Type" "Required" "Optional"`.
- `set-row`: one set in an `<ol class="set-list">`, `dict "S" <setSummary> "Ctx" $.Context "ShowMatter" true`.
  `s.summarizeSets(ctx, sets, today)` builds the rows.
- `nav`: the left navigation (the shell draws it).

### Classes (pages/style.css)

- Layout: `.page-body`, `.with-panel` and `.with-panel-main` (page plus side panel),
  `.section-title`, `.back-link`, `.lede`, `.muted`, `.sr` (screen reader only),
  `.kept-text` (keeps the line breaks of served text).
- Cards: `.card` with `.card-head`, `.card-title`, `.card-sub`, `.card-actions` (one
  `.btn-primary` per card); `.facts` (a `<dl>` of label and value pairs); `.form-card`.
- Requests: `.request` (id from `anchor .Number`) holding `.request-head` with
  `.request-tab` (the number on a file tab) and `.request-type`, then `.request-body`
  with `.request-plain`, `.request-served` and `.request-served-label`, `.request-parts`,
  `.request-hint`, `.request-answer`, `.request-objection`, `.request-notes`.
- Buttons: `.btn` with `.btn-primary`, `.btn-secondary` or `.btn-danger`; `.btn-small`;
  `.inline-form`.
- Forms: `.field`, `.field-help`, `.field-optional`, `fieldset.choice-list` with
  `label.choice`, `.choice-text`, `.choice-name`, `.choice-meta` (radio and check lists).
- Lists: `.set-list` / `.set-row`; `.due-list` / `.due-item` (compact rows for small
  frames); `.chips` / `.chip`.
- Tables: `.table`; add `.table-stack` and `data-label` on cells to stack rows on phones.
- Status: `.st-<key>`, `.badge`, `.strip`, `.strip-large`, `.progress`, `.due`,
  `.due-overdue`, `.due-today`, `.notice` with `.notice-done`, `.notice-attention`,
  `.notice-overdue`.
- Client: `.client-overview`, `.client-help`, `.todo-intro`, `.request-client`.
- Print: everything prints in the serif with navigation and buttons hidden; wrap a
  printable receipt in `.receipt`.

## Rules every page meets

- WCAG 2.1 AA: text contrast 4.5:1, borders and marks people need 3:1, visible focus
  (the accent ring; gold on the dark navigation), every status has a word.
- No sideways scroll at 375px. Test client pages at that width.
- No inline styles or scripts: the page CSP allows only the module's files.
- System fonts only. Nothing loads from outside the module.
- Motion stays off when the person asks for reduced motion.
- The writing rules in AGENTS.md, checked by `TestCopyRules` and `TestPagesDraw`.
