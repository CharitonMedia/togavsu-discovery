# Build rules for this repository

This repository is one Togavsu marketplace module, Discovery (`discovery`). Cursor lane agents build it; Claude Code
checks every pull request before it merges. docs/SPEC.md is this module's part of the approved batch 2 PRD.
docs/PRD-2.md is the approved second build (2026-12-18) and wins over SPEC.md where they differ; SPEC.md wins over
every other source.

## Ground rules

- **Public kit only.** Build only from github.com/CharitonMedia/togavsu's public kit (pkg/modulekit,
  cmd/togavsu-module, pkg/modulekit/coretest), its public API and its docs (docs/modules/MODULE-KIT.md,
  CORE-CHANGES.md, CORE-CHANGES-2.md), at the version go.mod pins. Never import the core's internal packages
  and never copy core code.
- **Gaps.** When the kit or the API lacks something you need, list it in the PR body under "Contributor gaps"
  with what you needed and why, and hold that part back in package/pending.yaml with the CORE item it waits on.
  Never work around a gap inside the module.
- **This repository only.** Never push, open pull requests or write to any other repository.
- **Self-contained.** Own schema `mod_discovery`, links to core records by id with ON DELETE RESTRICT, no copied core
  records, every file a core file record, other modules only through core-brokered contracts.
- **Agent endpoints.** Every screen action is also a JSON endpoint under /m/discovery/api/, listed in
  /m/discovery/api/openapi.json and the help guide.
- **Settings.** Every value a firm might change is a module setting checked by settings.CheckModule.
- **Credentials** come only at runtime from settings or the core's secret store, never from code, tests,
  fixtures, logs or commits. Tests build fake tokens at runtime.
- **Outside services** (Zoom, Google, NotebookLM, Stripe, AI providers) are fakes or local test servers in every
  test, and test helpers refuse any other host. AI goes through the core's createAiCall.
- **Time.** Stored times are timestamptz, "today" is the firm's time zone, date-only values stay dates.
- **Synthetic data only:** batch 1's fixture firm (Example Law LLC, attorney Jordan Testwell, matter 2026-0001
  Sample v. Placeholder, client Avery Sample, opposing party Riley Placeholder, county Testcounty). Never a real
  client name or document.
- **Reference material** (the full PRD and the working code this module is rebuilt from) is read-only background.
  Build fresh and clean, keep every working idea, and don't copy reference files into this repository.

## Writing rules for every word a person reads

- No em dashes and no double hyphens in place of one. Use a period, comma or semicolon.
- Never use the word "actually". Never write "own" in phrases like "your own firm" or "its own database".
- Never use "funnel"; say intake.
- Plain words on client pages. Each button says what it does.
- Don't name other legal software products in code, comments, docs, commits, branches or pull requests.

## Layout and CI

Use the batch 1 module layout (see CharitonMedia/togavsu-documents): go.mod, cmd/discovery/ with serve and package
subcommands, package/togavsu-module.yaml, package/pending.yaml, package/migrations/, pages/, an acceptance/ suite
on coretest, and a Dockerfile on a distroless runtime. Author Chariton Media, version 1.0.0. CI runs gofmt, go vet,
go test -race -timeout 0 against Postgres 17, togavsu-module check -installable -strict package and a docker build.
GitHub-hosted runners run that CI on every pull request (.github/workflows/ci.yml); Forgejo is the fallback.
Extra CI steps go in scripts/ci/extra.sh, which CI runs when it exists. You can't change .forgejo/, AGENTS.md or
docs/SPEC.md; propose a change in the PR body under "Proposed change".

## Done

Done means every acceptance criterion in docs/SPEC.md passes in the acceptance suite, failure paths included, or
is listed as pending with the CORE item it waits on. Never skip, disable or weaken a test to get green, and set no
time limit or timeout that docs/SPEC.md doesn't state.
