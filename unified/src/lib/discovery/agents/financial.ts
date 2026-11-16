/**
 * Financial specialist agent — PROCESSING-SPEC §4.2 Financial Track.
 * Doc types: bank_statement, credit_card_statement, financial_statement.
 */

import type { TrackSpec } from "./shared";

export const FINANCIAL_SPEC: TrackSpec = {
  name: "financial",
  docTypes: new Set(["bank_statement", "credit_card_statement", "financial_statement"]),
  extractionInstructions: [
    "- institution_name: string | null",
    "- account_number_last4: string | null",
    "- account_type: string | null (e.g. checking, savings, credit card, brokerage)",
    "- statement_period: { start_date: string|null, end_date: string|null }  (ISO YYYY-MM-DD when determinable)",
    "- opening_balance: number | null",
    "- closing_balance: number | null",
    "- transactions: Array of { date: string, description: string, amount: number, direction: 'debit'|'credit' }",
    "- notable_items: string[] — large, round-number, or unusual-payee transactions",
  ].join("\n"),
  extractionExampleSchema:
    '{"institution_name": "Chase", "account_number_last4": "1234", "account_type": "checking", ' +
    '"statement_period": {"start_date": "2026-03-01", "end_date": "2026-03-31"}, ' +
    '"opening_balance": 4200.17, "closing_balance": 3891.44, ' +
    '"transactions": [{"date": "2026-03-05", "description": "PAYROLL DIRECT DEP", "amount": 2500.00, "direction": "credit"}], ' +
    '"notable_items": ["$10000 round-number transfer to account ending 9876 on 03-15"], ' +
    '"responsiveness": {"assessment": "responsive", "notes": "bank statement matches the request\'s date scope"}, ' +
    '"privilege": {"flagged": false, "basis": null, "notes": null}}',
};
