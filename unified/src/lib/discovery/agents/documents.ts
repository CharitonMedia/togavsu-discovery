/**
 * Documents specialist agent — PROCESSING-SPEC §4.2 Documents Track.
 * Doc types: receipt, legal_document, unknown.
 * Catchall for items that don't fit a more specific track.
 */

import type { TrackSpec } from "./shared";

export const DOCUMENTS_SPEC: TrackSpec = {
  name: "documents",
  docTypes: new Set(["receipt", "legal_document", "unknown"]),
  extractionInstructions: [
    "- document_type: string | null (e.g. receipt, court order, judgment, pleading, unknown)",
    "- description: string | null — short characterization of what the document is",
    "- key_parties: string[] — named parties, entities, or counterparties",
    "- key_dates: Array of { label: string, date: string }",
    "- amounts: Array of { label: string, amount: number, currency: string } (receipts, settlements, etc.)",
    "- flags: { appears_relevant: boolean, needs_human_review: boolean }",
    "- flag_notes: string | null",
  ].join("\n"),
  extractionExampleSchema:
    '{"document_type": "legal_document", ' +
    '"description": "Adair County family court order re: temporary custody schedule", ' +
    '"key_parties": ["John Smith", "Jane Smith", "Judge Hollis"], ' +
    '"key_dates": [{"label": "signed", "date": "2026-01-22"}], ' +
    '"amounts": [], ' +
    '"flags": {"appears_relevant": true, "needs_human_review": false}, ' +
    '"flag_notes": null, ' +
    '"responsiveness": {"assessment": "responsive", "notes": "court order within the requested family-law category"}, ' +
    '"privilege": {"flagged": false, "basis": null, "notes": null}}',
};
