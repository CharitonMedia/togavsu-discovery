/**
 * Communications specialist agent — PROCESSING-SPEC §4.2 Communications Track.
 * Doc types: correspondence, text_messages, social_media.
 */

import type { TrackSpec } from "./shared";

export const COMMUNICATIONS_SPEC: TrackSpec = {
  name: "communications",
  docTypes: new Set(["correspondence", "text_messages", "social_media"]),
  extractionInstructions: [
    "- parties: Array of { role: 'sender'|'recipient'|'participant', identifier: string }",
    "- date_range: { start: string|null, end: string|null }",
    "- platform: string | null (email, SMS, Facebook, Snapchat, etc.)",
    "- summary: string | null — 1-3 sentence summary of key content",
    "- flags: { threats: boolean, admissions: boolean, contradictions: boolean, parenting_references: boolean, financial_disclosures: boolean }",
    "- flagged_excerpts: Array of { flag_type: string, date: string|null, verbatim: string } — verbatim excerpts of flagged items only",
  ].join("\n"),
  extractionExampleSchema:
    '{"parties": [{"role": "sender", "identifier": "John Smith"}, {"role": "recipient", "identifier": "Jane Smith"}], ' +
    '"date_range": {"start": "2026-01-14", "end": "2026-03-20"}, ' +
    '"platform": "SMS", ' +
    '"summary": "Series of texts between divorcing parties covering childcare pickup schedule and one argument re: spending.", ' +
    '"flags": {"threats": false, "admissions": true, "contradictions": false, "parenting_references": true, "financial_disclosures": true}, ' +
    '"flagged_excerpts": [{"flag_type": "admissions", "date": "2026-02-03", "verbatim": "fine, I took the $2k from the joint account"}], ' +
    '"responsiveness": {"assessment": "partially_responsive", "notes": "texts cover the requested date range but mix unrelated threads"}, ' +
    '"privilege": {"flagged": false, "basis": null, "notes": null}}',
};
