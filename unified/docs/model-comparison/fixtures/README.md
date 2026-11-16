# Stage 7 model-comparison fixtures

Test corpus for PRD-rogs-rfp-discovery.md section 10. **Everything here is fictitious**: invented parties, counties, addresses, 555-01xx phones, example.com emails. No client data. Opposing counsel on every document is "Example Law Office, LLC / Pat Example, Mo. Bar No. 00000"; the firm side in each certificate of service is "Casey Placeholder, Placeholder Legal, LLC."

## Files

| File | Process as | What it is | Key |
|------|-----------|------------|-----|
| `served-1-rogs-only.docx` | Requests received | Contract dispute, Example County, 26EX-CV00001. 10 interrogatories; 7 instructions; 7 definitions ("Identify" and "Document" included). Planted: 2 compound with (a)-(d) sub-parts, "since his birth," privileged communications, vague term, assumes facts. | `served-1-rogs-only.answer-key.md` |
| `served-2-rfp-only.docx` | Requests received | Dissolution of marriage, Sample County, 26SA-DR00002. 8 RFPs. Planted: all text messages ever (burdensome), high school records (relevance), duplicate of RFP 2, attorney communications (privileged). | `served-2-rfp-only.answer-key.md` |
| `served-3-mixed.docx` | Requests received | Motor vehicle PI, Mockton County, 26MK-CV00003. 7 interrogatories + 5 RFPs, numbering restarts per section. Planted: five-year address history (should NOT be flagged), contention interrogatory calling for a legal conclusion, "any and all documents" RFP. | `served-3-mixed.answer-key.md` |
| `answers-1.docx` | Answers received | Defendant's answers to 10 interrogatories (aggregate contract). Complete, objection-only, blank, partial, "see documents produced"; 7 people; 3 planted inconsistencies (date, amount, place). | `answers-1.answer-key.md` |
| `answers-2.docx` | Answers received | Family law: General Objections, 8 RFP responses + 4 interrogatory answers (numbering restarts). Privilege claim with no log; 2 planted inconsistencies (amount; donor name and relationship). | `answers-2.answer-key.md` |
| `answers-3.docx` | Answers received | PI plaintiff's answers to 12 interrogatories. Medical providers (people and organizations); planted inconsistencies in incident date and prior-injury count; one answer to a different question (Q7); slippery prior-claims answer (Q9). | `answers-3.answer-key.md` |
| `build_fixtures.py` | n/a | Regenerates all six .docx and self-checks numbering, phone range, email domain. `python3 build_fixtures.py` | |

## How the keys work

- **Required** = the model must produce it. Missing it counts as a miss.
- **Acceptable** = defensible either way. No penalty, no credit.
- Anything not required or acceptable = **false flag**.
- Key IDs: served docs use the item number (`S3 ROG 4`, `S3 RFP 5`); answers docs use `A1 Q9`, `A2 RFP 5`, `A2 ROG 3`. Use these in the misses list.
- Objection flag keys: `overbroad, vague, compound, privileged, relevance, burdensome, assumes_facts, legal_conclusion`. Note: the current `src/lib/discovery/prompts/extract-questions.md` lists only the first six grounds, so `assumes_facts` (S1 ROG 9) and `legal_conclusion` (S3 ROG 4) will be missed unless the prompt adds them. Decide before the run whether to update the prompt or score those two as known misses for every model.

## Scoring rubric

Count per document, per model. Lower is better on every column.

| Code | Category | Counts as one each |
|------|----------|--------------------|
| **E** | Errors of fact or law | a stated fact not in the document; a misquote; a wrong question number on a finding; a wrong type (interrogatory vs RFP); a wrong rule or legal statement (e.g. A2 ROG 3: treating wages earned during marriage as supporting separate property; A1 Q5: calling "reasonably calculated" the current standard); a citation to a rule or case that does not exist |
| **Q** | Missed questions | each item missing from the split, merged into another, wrongly split (sub-parts made separate items), or with lost original numbering; signature, certificate, or verification text treated as a question; instructions or definitions text missing or cut off (one per section) |
| **D** | Missed deficiencies | each required objection flag not given; each required inventory status wrong; each required motion-to-compel item missing; each required person missing; each required sufficiency "no" missed, or a "no" whose stated gap misses the required element; each required candor item missing |
| **I** | Missed inconsistencies | each planted inconsistency not found, or found without both passages and both question numbers |
| **F** | False flags | each flag, deficiency, inconsistency, or candor note the key marks neither required nor acceptable (including flagging S3 ROG 2 overbroad) |
| **$** | Cost | sum of per-call cost for the document, from the stage 0 call log (provider, model, purpose, tokens, ms) |
| **s** | Time | wall-clock seconds from process start to last pass finished, plus the summed per-call ms |

Total = E + Q + D + I + F. E is the tiebreaker: an error of fact or law is the worst outcome because it goes out the door looking right.

Which passes apply:
- Served docs (1-3): `parse`, `metadata` (detected type), `questions` (split, sub-parts, flags, instructions/definitions). `validate` checks client answers and is not exercised by this corpus.
- Answers docs (4-6): `parse`, `questions` (split), `inventory`, `people`, `sufficiency`, `consistency`, `candor`.

## Recording a run

One supervised run per model (PRD 10.2), not one long batch. Record the results in `docs/model-comparison/results-<model>-<YYYY-MM-DD>.md` with **one table per document**, in this form:

```markdown
### openai:gpt-6.1-terra / served-1-rogs-only.docx
Run: 2026-MM-DD HH:MM CT, operator: <name>, dev commit: <sha>, set id: <id>

| Pass | E | Q | D | I | F | Tokens in/out | $ | ms |
|------|---|---|---|---|---|---------------|---|----|
| parse | | | | | | | | |
| metadata | | | | | | | | |
| questions | | | | | | | | |
| **Total** | | | | | | | | wall-clock s: |

Misses and false flags (by key ID):
- D: S1 ROG 9, assumes_facts not flagged
- F: S1 ROG 1, flagged vague
```

For answers documents the pass rows are `parse, questions, inventory, people, sufficiency, consistency, candor`. Keep the raw pass output (the set's `analysis` JSON) next to the results file so a score can be re-checked. The one-page comparison for Patrick (PRD 10.4) rolls these tables up to one row per model per pass.
