/**
 * Medical specialist agent — PROCESSING-SPEC §4.2 Medical Track.
 * Doc types: medical_record, pharmacy_record, medical_authorization.
 */

import type { TrackSpec } from "./shared";

export const MEDICAL_SPEC: TrackSpec = {
  name: "medical",
  docTypes: new Set(["medical_record", "pharmacy_record", "medical_authorization"]),
  extractionInstructions: [
    "- provider_name: string | null",
    "- provider_type: string | null (e.g. hospital, primary-care, pharmacy, specialist)",
    "- patient_name: string | null",
    "- date_range: { start: string|null, end: string|null }",
    "- diagnoses: string[] — verbatim diagnostic codes or named conditions observed in the record",
    "- treatments: string[]",
    "- medications: Array of { name: string, dosage: string|null, prescriber: string|null }",
    "- flags: { custody_relevance: boolean, fitness_relevance: boolean, mental_health_noted: boolean, substance_use_noted: boolean }",
    "- flag_notes: string | null — short explanation of any flag set true",
  ].join("\n"),
  extractionExampleSchema:
    '{"provider_name": "Kirksville Primary Care", "provider_type": "primary-care", ' +
    '"patient_name": "John Smith", ' +
    '"date_range": {"start": "2025-11-01", "end": "2026-02-12"}, ' +
    '"diagnoses": ["Generalized anxiety disorder"], ' +
    '"treatments": ["Weekly therapy referral"], ' +
    '"medications": [{"name": "Sertraline", "dosage": "50mg daily", "prescriber": "Dr. Patel"}], ' +
    '"flags": {"custody_relevance": true, "fitness_relevance": false, "mental_health_noted": true, "substance_use_noted": false}, ' +
    '"flag_notes": "mental-health diagnosis noted; may be relevant to custody assessment", ' +
    '"responsiveness": {"assessment": "responsive", "notes": "records fall within requested 12-month window"}, ' +
    '"privilege": {"flagged": false, "basis": null, "notes": null}}',
};
