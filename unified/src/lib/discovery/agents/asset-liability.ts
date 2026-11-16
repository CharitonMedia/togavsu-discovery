/**
 * Asset/Liability specialist agent — PROCESSING-SPEC §4.2 Asset/Liability Track.
 * Doc types: loan_document, appraisal, insurance_policy.
 */

import type { TrackSpec } from "./shared";

export const ASSET_LIABILITY_SPEC: TrackSpec = {
  name: "asset-liability",
  docTypes: new Set(["loan_document", "appraisal", "insurance_policy"]),
  extractionInstructions: [
    "- item_category: 'asset' | 'liability' | 'insurance'",
    "- item_type: string | null (e.g. mortgage, auto loan, real-estate appraisal, life policy)",
    "- description: string | null",
    "- current_value: number | null",
    "- balance: number | null (for liabilities)",
    "- institution: string | null (lender / insurer / appraiser)",
    "- counterparty: string | null",
    "- key_dates: { origination: string|null, maturity: string|null, valuation: string|null, policy_start: string|null, policy_end: string|null }",
  ].join("\n"),
  extractionExampleSchema:
    '{"item_category": "liability", "item_type": "mortgage", ' +
    '"description": "First-position mortgage on 123 Main St, Kirksville, MO", ' +
    '"current_value": null, "balance": 184300.22, ' +
    '"institution": "Truman Bank", "counterparty": null, ' +
    '"key_dates": {"origination": "2022-07-14", "maturity": "2052-07-14", "valuation": null, "policy_start": null, "policy_end": null}, ' +
    '"responsiveness": {"assessment": "responsive", "notes": "mortgage doc matches request for real-estate liabilities"}, ' +
    '"privilege": {"flagged": false, "basis": null, "notes": null}}',
};
