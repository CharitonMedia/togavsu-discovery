/**
 * Evidence specialist agent — PROCESSING-SPEC §4.2 Evidence Track.
 * Doc types: photo, video, audio.
 * Note: media files typically have no extractable text — this agent works
 * primarily from filename, file_type, and any metadata accompanying the
 * sidecar. It does NOT attempt to analyze the media content itself.
 */

import type { TrackSpec } from "./shared";

export const EVIDENCE_SPEC: TrackSpec = {
  name: "evidence",
  docTypes: new Set(["photo", "video", "audio"]),
  extractionInstructions: [
    "- media_type: 'photo' | 'video' | 'audio'",
    "- file_metadata: { date: string|null, location: string|null, device: string|null } (from filename / EXIF hints if visible)",
    "- content_description: string | null — what the file depicts / contains, based on filename and any visible hints",
    "- relevance_assessment: string | null — why this matters (or does not) to the specific request",
    "- flags: { children_depicted: boolean, property_depicted: boolean, parties_depicted: boolean, date_inconsistencies: boolean }",
  ].join("\n"),
  extractionExampleSchema:
    '{"media_type": "photo", ' +
    '"file_metadata": {"date": "2026-03-12", "location": null, "device": null}, ' +
    '"content_description": "Photo filename suggests kitchen damage after reported flood; no EXIF available", ' +
    '"relevance_assessment": "Request covers damage to marital residence; photo appears on-point", ' +
    '"flags": {"children_depicted": false, "property_depicted": true, "parties_depicted": false, "date_inconsistencies": false}, ' +
    '"responsiveness": {"assessment": "responsive", "notes": "photo of requested property damage"}, ' +
    '"privilege": {"flagged": false, "basis": null, "notes": null}}',
};
