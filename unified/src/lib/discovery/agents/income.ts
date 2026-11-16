/**
 * Income specialist agent — PROCESSING-SPEC §4.2 Income Track.
 * Doc types: paystub, tax_return, retirement_plan.
 */

import type { TrackSpec } from "./shared";

export const INCOME_SPEC: TrackSpec = {
  name: "income",
  docTypes: new Set(["paystub", "tax_return", "retirement_plan"]),
  extractionInstructions: [
    "- employer_name: string | null",
    "- pay_period: { start_date: string|null, end_date: string|null }  (paystubs)",
    "- year_to_date: { gross: number|null, net: number|null, taxes: number|null }  (paystubs)",
    "- gross_income: number | null",
    "- net_income: number | null",
    "- deductions: Array of { name: string, amount: number }",
    "- tax_year: string | null (returns)",
    "- filing_status: string | null (returns)",
    "- agi: number | null (returns)",
    "- total_income: number | null (returns)",
    "- retirement: { account_balance: number|null, contribution_rate: string|null, plan_type: string|null }",
  ].join("\n"),
  extractionExampleSchema:
    '{"employer_name": "ACME Co", "pay_period": {"start_date": "2026-03-16", "end_date": "2026-03-31"}, ' +
    '"year_to_date": {"gross": 18000, "net": 13200, "taxes": 3800}, ' +
    '"gross_income": 3000, "net_income": 2200, ' +
    '"deductions": [{"name": "401k", "amount": 180}], ' +
    '"tax_year": null, "filing_status": null, "agi": null, "total_income": null, ' +
    '"retirement": {"account_balance": null, "contribution_rate": "6%", "plan_type": "401(k)"}, ' +
    '"responsiveness": {"assessment": "responsive", "notes": "paystub for the requested period"}, ' +
    '"privilege": {"flagged": false, "basis": null, "notes": null}}',
};
