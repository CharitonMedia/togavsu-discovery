/**
 * Tier 2 aggregator — PROCESSING-SPEC §5.
 *
 * Aggregates all per-request Tier 1 extracts for a matter into a unified
 * opposing-party picture:
 *   - Financial picture (income sources, accounts, assets, liabilities)
 *   - Chronological timeline across all produced documents
 *   - Inconsistency / gap flags
 *   - Attorney-ready narrative summary
 *
 * This module is I/O-free. It takes already-loaded Tier1Extract objects and
 * returns structured output. The `tier2-output` module handles NAS reads
 * and atomic writes.
 *
 * Interrogatory answer ingestion (Rogs-Received) is out of scope for this
 * first build — see TASK-rfp-civil-tier2.md open items. Gap flags therefore
 * derive from the RFP production alone: statement-period gaps within an
 * account, accounts referenced in transactions but never produced, and
 * requests with no responsive documents.
 */

import type { Tier1Extract, Tier1ExtractFile } from "./tier1-output";

// ---------------------------------------------------------------------------
// Output types
// ---------------------------------------------------------------------------

export interface Tier2Matter {
  /** Live v3 matter id (matters.id uuid). */
  matter_id: string;
  client_name: string;
  case_name: string;
}

export interface StatementPeriod {
  start_date: string | null;
  end_date: string | null;
  opening_balance: number | null;
  closing_balance: number | null;
  source_request_id: string;
  source_filename: string;
}

export interface Tier2Account {
  account_key: string; // normalized institution|last4|type
  institution_name: string | null;
  account_number_last4: string | null;
  account_type: string | null;
  statement_periods: StatementPeriod[];
  latest_known_balance: number | null;
  latest_balance_date: string | null;
}

export interface Tier2IncomeSource {
  employer_name: string | null;
  tax_year: string | null;
  periods: Array<{
    start_date: string | null;
    end_date: string | null;
    gross_income: number | null;
    net_income: number | null;
    ytd_gross: number | null;
    ytd_net: number | null;
    source_request_id: string;
    source_filename: string;
  }>;
  returns: Array<{
    tax_year: string | null;
    filing_status: string | null;
    agi: number | null;
    total_income: number | null;
    source_request_id: string;
    source_filename: string;
  }>;
  retirement: Array<{
    plan_type: string | null;
    account_balance: number | null;
    contribution_rate: string | null;
    source_request_id: string;
    source_filename: string;
  }>;
}

export interface Tier2AssetLiability {
  item_category: "asset" | "liability" | "insurance" | "unknown";
  item_type: string | null;
  description: string | null;
  current_value: number | null;
  balance: number | null;
  institution: string | null;
  counterparty: string | null;
  key_dates: Record<string, string | null>;
  source_request_id: string;
  source_filename: string;
}

export interface Tier2Gap {
  kind:
    | "statement_period_gap"
    | "referenced_account_not_produced"
    | "request_with_no_responsive_docs";
  account_key?: string;
  request_id?: string;
  description: string;
}

export interface Tier2FinancialPicture {
  generated_at: string;
  matter: Tier2Matter;
  income_sources: Tier2IncomeSource[];
  accounts: Tier2Account[];
  assets: Tier2AssetLiability[];
  liabilities: Tier2AssetLiability[];
  insurance: Tier2AssetLiability[];
  gaps: Tier2Gap[];
}

export type TimelineEventKind =
  | "financial_transaction"
  | "statement_period"
  | "communication"
  | "flagged_excerpt"
  | "medical_date_range"
  | "asset_liability_date"
  | "document_date"
  | "paystub_period"
  | "tax_year";

export interface Tier2TimelineEvent {
  date: string; // ISO YYYY-MM-DD
  kind: TimelineEventKind;
  description: string;
  amount: number | null;
  direction: "debit" | "credit" | null;
  source: {
    request_id: string;
    filename: string;
    agent: string;
  };
}

export interface Tier2Timeline {
  generated_at: string;
  matter: Tier2Matter;
  events: Tier2TimelineEvent[];
}

export interface Tier2AggregationInput {
  matter: Tier2Matter;
  /** All `tier1-extract.json` payloads for the matter's RFP-Received track. */
  tier1Extracts: Tier1Extract[];
  /** Optional — for deterministic tests. */
  nowIso?: () => string;
}

export interface Tier2AggregationResult {
  financialPicture: Tier2FinancialPicture;
  timeline: Tier2Timeline;
  flagsMarkdown: string;
  summaryMarkdown: string;
}

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

function nowIsoDefault(): string {
  return new Date().toISOString();
}

function toStringOrNull(v: unknown): string | null {
  if (typeof v === "string" && v.trim() !== "") return v;
  return null;
}

function toNumberOrNull(v: unknown): number | null {
  if (typeof v === "number" && Number.isFinite(v)) return v;
  if (typeof v === "string") {
    const n = Number(v.replace(/[,$\s]/g, ""));
    if (Number.isFinite(n)) return n;
  }
  return null;
}

/** Normalize a date-ish value to YYYY-MM-DD, or null if we cannot. */
export function normalizeDate(v: unknown): string | null {
  const s = toStringOrNull(v);
  if (!s) return null;
  // Already ISO-ish (YYYY-MM-DD[ T...])
  const isoMatch = s.match(/^(\d{4})-(\d{2})-(\d{2})/);
  if (isoMatch) {
    const [, y, m, d] = isoMatch;
    const yi = Number(y);
    const mi = Number(m);
    const di = Number(d);
    if (yi >= 1900 && yi <= 2200 && mi >= 1 && mi <= 12 && di >= 1 && di <= 31) {
      return `${y}-${m}-${d}`;
    }
  }
  // Try Date parsing as a fallback (covers e.g. "March 15, 2026")
  const parsed = new Date(s);
  if (!isNaN(parsed.getTime())) {
    const y = parsed.getUTCFullYear();
    const m = String(parsed.getUTCMonth() + 1).padStart(2, "0");
    const d = String(parsed.getUTCDate()).padStart(2, "0");
    if (y >= 1900 && y <= 2200) return `${y}-${m}-${d}`;
  }
  return null;
}

function getRecord(v: unknown): Record<string, unknown> | null {
  if (v && typeof v === "object" && !Array.isArray(v)) {
    return v as Record<string, unknown>;
  }
  return null;
}

function getArray(v: unknown): unknown[] {
  return Array.isArray(v) ? v : [];
}

function accountKey(args: {
  institution: string | null;
  last4: string | null;
  type: string | null;
}): string {
  const i = (args.institution ?? "").toLowerCase().trim();
  const l = (args.last4 ?? "").trim();
  const t = (args.type ?? "").toLowerCase().trim();
  return `${i || "unknown"}|${l || "unknown"}|${t || "unknown"}`;
}

/** Walk every agent record across every file in every extract. */
function* walkAgents(
  extracts: Tier1Extract[],
): Generator<{
  requestId: string;
  file: Tier1ExtractFile;
  agent: Tier1ExtractFile["agents"][number];
}> {
  for (const extract of extracts) {
    for (const file of extract.files) {
      for (const agent of file.agents) {
        yield { requestId: extract.request_id, file, agent };
      }
    }
  }
}

// ---------------------------------------------------------------------------
// Financial aggregation
// ---------------------------------------------------------------------------

function aggregateAccounts(extracts: Tier1Extract[]): Tier2Account[] {
  const byKey = new Map<string, Tier2Account>();
  for (const { requestId, file, agent } of walkAgents(extracts)) {
    if (agent.agent !== "financial") continue;
    const ex = agent.extraction;
    const institution = toStringOrNull(ex.institution_name);
    const last4 = toStringOrNull(ex.account_number_last4);
    const type = toStringOrNull(ex.account_type);
    if (!institution && !last4) continue; // nothing to index by

    const key = accountKey({ institution, last4, type });
    const sp = getRecord(ex.statement_period);
    const period: StatementPeriod = {
      start_date: normalizeDate(sp?.start_date),
      end_date: normalizeDate(sp?.end_date),
      opening_balance: toNumberOrNull(ex.opening_balance),
      closing_balance: toNumberOrNull(ex.closing_balance),
      source_request_id: requestId,
      source_filename: file.filename,
    };

    const existing = byKey.get(key);
    if (existing) {
      existing.statement_periods.push(period);
      if (!existing.institution_name && institution) existing.institution_name = institution;
      if (!existing.account_number_last4 && last4) existing.account_number_last4 = last4;
      if (!existing.account_type && type) existing.account_type = type;
    } else {
      byKey.set(key, {
        account_key: key,
        institution_name: institution,
        account_number_last4: last4,
        account_type: type,
        statement_periods: [period],
        latest_known_balance: null,
        latest_balance_date: null,
      });
    }
  }

  for (const acct of byKey.values()) {
    acct.statement_periods.sort((a, b) => (a.start_date ?? "").localeCompare(b.start_date ?? ""));
    const withClosing = acct.statement_periods.filter(
      (p) => p.closing_balance !== null && p.end_date !== null,
    );
    if (withClosing.length > 0) {
      const latest = withClosing[withClosing.length - 1];
      acct.latest_known_balance = latest.closing_balance;
      acct.latest_balance_date = latest.end_date;
    }
  }

  return Array.from(byKey.values()).sort((a, b) => a.account_key.localeCompare(b.account_key));
}

function aggregateIncome(extracts: Tier1Extract[]): Tier2IncomeSource[] {
  // Key income sources by employer (for paystubs) or by tax_year (for returns).
  // Retirement entries hang off the matching employer when employer_name is
  // present, otherwise an `(unspecified employer)` bucket.
  const sources = new Map<string, Tier2IncomeSource>();

  function ensure(key: string, employer: string | null, taxYear: string | null): Tier2IncomeSource {
    let src = sources.get(key);
    if (!src) {
      src = {
        employer_name: employer,
        tax_year: taxYear,
        periods: [],
        returns: [],
        retirement: [],
      };
      sources.set(key, src);
    }
    if (!src.employer_name && employer) src.employer_name = employer;
    if (!src.tax_year && taxYear) src.tax_year = taxYear;
    return src;
  }

  for (const { requestId, file, agent } of walkAgents(extracts)) {
    if (agent.agent !== "income") continue;
    const ex = agent.extraction;
    const employer = toStringOrNull(ex.employer_name);
    const taxYear = toStringOrNull(ex.tax_year);
    const key = employer
      ? `employer:${employer.toLowerCase()}`
      : taxYear
        ? `tax:${taxYear}`
        : `unspecified:${requestId}:${file.filename}`;
    const src = ensure(key, employer, taxYear);

    const pp = getRecord(ex.pay_period);
    const ytd = getRecord(ex.year_to_date);
    const hasPeriod =
      pp !== null ||
      ex.gross_income !== undefined ||
      ex.net_income !== undefined ||
      ytd !== null;
    if (hasPeriod) {
      src.periods.push({
        start_date: normalizeDate(pp?.start_date),
        end_date: normalizeDate(pp?.end_date),
        gross_income: toNumberOrNull(ex.gross_income),
        net_income: toNumberOrNull(ex.net_income),
        ytd_gross: toNumberOrNull(ytd?.gross),
        ytd_net: toNumberOrNull(ytd?.net),
        source_request_id: requestId,
        source_filename: file.filename,
      });
    }

    const hasReturn =
      taxYear !== null ||
      ex.filing_status !== undefined ||
      ex.agi !== undefined ||
      ex.total_income !== undefined;
    if (hasReturn && (taxYear || toNumberOrNull(ex.agi) !== null || toNumberOrNull(ex.total_income) !== null)) {
      src.returns.push({
        tax_year: taxYear,
        filing_status: toStringOrNull(ex.filing_status),
        agi: toNumberOrNull(ex.agi),
        total_income: toNumberOrNull(ex.total_income),
        source_request_id: requestId,
        source_filename: file.filename,
      });
    }

    const ret = getRecord(ex.retirement);
    if (ret && (ret.plan_type || ret.account_balance || ret.contribution_rate)) {
      src.retirement.push({
        plan_type: toStringOrNull(ret.plan_type),
        account_balance: toNumberOrNull(ret.account_balance),
        contribution_rate: toStringOrNull(ret.contribution_rate),
        source_request_id: requestId,
        source_filename: file.filename,
      });
    }
  }

  for (const src of sources.values()) {
    src.periods.sort((a, b) => (a.start_date ?? "").localeCompare(b.start_date ?? ""));
  }
  return Array.from(sources.values()).sort((a, b) =>
    (a.employer_name ?? a.tax_year ?? "").localeCompare(b.employer_name ?? b.tax_year ?? ""),
  );
}

function aggregateAssetsLiabilities(
  extracts: Tier1Extract[],
): { assets: Tier2AssetLiability[]; liabilities: Tier2AssetLiability[]; insurance: Tier2AssetLiability[] } {
  const all: Tier2AssetLiability[] = [];
  for (const { requestId, file, agent } of walkAgents(extracts)) {
    if (agent.agent !== "asset-liability") continue;
    const ex = agent.extraction;
    const rawCategory = toStringOrNull(ex.item_category);
    let category: Tier2AssetLiability["item_category"] = "unknown";
    if (rawCategory === "asset") category = "asset";
    else if (rawCategory === "liability") category = "liability";
    else if (rawCategory === "insurance") category = "insurance";

    const keyDatesRaw = getRecord(ex.key_dates) ?? {};
    const keyDates: Record<string, string | null> = {};
    for (const [k, v] of Object.entries(keyDatesRaw)) {
      keyDates[k] = normalizeDate(v);
    }

    all.push({
      item_category: category,
      item_type: toStringOrNull(ex.item_type),
      description: toStringOrNull(ex.description),
      current_value: toNumberOrNull(ex.current_value),
      balance: toNumberOrNull(ex.balance),
      institution: toStringOrNull(ex.institution),
      counterparty: toStringOrNull(ex.counterparty),
      key_dates: keyDates,
      source_request_id: requestId,
      source_filename: file.filename,
    });
  }

  return {
    assets: all.filter((a) => a.item_category === "asset"),
    liabilities: all.filter((a) => a.item_category === "liability"),
    insurance: all.filter((a) => a.item_category === "insurance"),
  };
}

// ---------------------------------------------------------------------------
// Gap detection
// ---------------------------------------------------------------------------

function addDays(iso: string, days: number): string {
  const d = new Date(`${iso}T00:00:00Z`);
  d.setUTCDate(d.getUTCDate() + days);
  const y = d.getUTCFullYear();
  const m = String(d.getUTCMonth() + 1).padStart(2, "0");
  const dd = String(d.getUTCDate()).padStart(2, "0");
  return `${y}-${m}-${dd}`;
}

function detectStatementGaps(accounts: Tier2Account[]): Tier2Gap[] {
  const gaps: Tier2Gap[] = [];
  for (const acct of accounts) {
    const sorted = acct.statement_periods
      .filter((p) => p.start_date !== null && p.end_date !== null)
      .sort((a, b) => (a.start_date ?? "").localeCompare(b.start_date ?? ""));

    for (let i = 1; i < sorted.length; i++) {
      const prev = sorted[i - 1];
      const next = sorted[i];
      if (!prev.end_date || !next.start_date) continue;
      const expectedNextStart = addDays(prev.end_date, 1);
      if (next.start_date > expectedNextStart) {
        gaps.push({
          kind: "statement_period_gap",
          account_key: acct.account_key,
          description: `Account ${acct.institution_name ?? "(unknown)"} •••${acct.account_number_last4 ?? "?"} has a gap: prior period ended ${prev.end_date}, next period starts ${next.start_date}.`,
        });
      }
    }
  }
  return gaps;
}

function detectReferencedButNotProducedAccounts(
  extracts: Tier1Extract[],
  producedAccounts: Tier2Account[],
): Tier2Gap[] {
  const producedLast4 = new Set<string>();
  for (const acct of producedAccounts) {
    if (acct.account_number_last4) producedLast4.add(acct.account_number_last4);
  }

  const seen = new Set<string>();
  const gaps: Tier2Gap[] = [];
  for (const { requestId, file, agent } of walkAgents(extracts)) {
    if (agent.agent !== "financial") continue;
    const notables = getArray(agent.extraction.notable_items);
    for (const raw of notables) {
      const s = typeof raw === "string" ? raw : null;
      if (!s) continue;
      // Match only when the 4-digit number is clearly labeled as an account.
      // The "account [ending|#|number]" prefix is required, OR a bullet/star
      // masking prefix (••••1234 / ****1234 / ***1234) is required. Prevents
      // false positives on dollar amounts and stray 4-digit numbers like
      // "2024 dollars" or "$1500". QC Tier 2 Finding #1.
      const pattern =
        /(?:\baccount[\s-]*(?:ending|#|number|no\.?)?\s*(\d{4})\b)|(?:[•*]{3,}\s*(\d{4})\b)/gi;
      const matches = Array.from(s.matchAll(pattern)).map((m) => m[1] ?? m[2]);
      for (const last4 of matches) {
        if (!last4) continue;
        if (producedLast4.has(last4)) continue;
        const key = `${last4}:${requestId}:${file.filename}`;
        if (seen.has(key)) continue;
        seen.add(key);
        gaps.push({
          kind: "referenced_account_not_produced",
          description: `Transaction in ${file.filename} (${requestId}) references account ending ${last4} but no statements for that account were produced.`,
        });
      }
    }
  }
  return gaps;
}

function detectEmptyRequests(extracts: Tier1Extract[]): Tier2Gap[] {
  const gaps: Tier2Gap[] = [];
  for (const extract of extracts) {
    if (extract.files.length === 0) {
      gaps.push({
        kind: "request_with_no_responsive_docs",
        request_id: extract.request_id,
        description: `${extract.request_id}: no documents were processed for this request.`,
      });
      continue;
    }
    const anyResponsive = extract.files.some(
      (f) =>
        f.consolidated_responsiveness.assessment === "responsive" ||
        f.consolidated_responsiveness.assessment === "partially_responsive",
    );
    if (!anyResponsive) {
      gaps.push({
        kind: "request_with_no_responsive_docs",
        request_id: extract.request_id,
        description: `${extract.request_id}: produced documents but none were assessed responsive (${extract.files.length} file(s) reviewed).`,
      });
    }
  }
  return gaps;
}

// ---------------------------------------------------------------------------
// Timeline
// ---------------------------------------------------------------------------

function buildTimelineEvents(extracts: Tier1Extract[]): Tier2TimelineEvent[] {
  const events: Tier2TimelineEvent[] = [];

  for (const { requestId, file, agent } of walkAgents(extracts)) {
    const source = { request_id: requestId, filename: file.filename, agent: agent.agent };
    const ex = agent.extraction;

    if (agent.agent === "financial") {
      const sp = getRecord(ex.statement_period);
      const start = normalizeDate(sp?.start_date);
      const end = normalizeDate(sp?.end_date);
      if (start && end) {
        events.push({
          date: start,
          kind: "statement_period",
          description: `Statement period begins — ${toStringOrNull(ex.institution_name) ?? "unknown institution"} •••${toStringOrNull(ex.account_number_last4) ?? "?"}`,
          amount: toNumberOrNull(ex.opening_balance),
          direction: null,
          source,
        });
        events.push({
          date: end,
          kind: "statement_period",
          description: `Statement period ends — ${toStringOrNull(ex.institution_name) ?? "unknown institution"} •••${toStringOrNull(ex.account_number_last4) ?? "?"}`,
          amount: toNumberOrNull(ex.closing_balance),
          direction: null,
          source,
        });
      }
      for (const txRaw of getArray(ex.transactions)) {
        const tx = getRecord(txRaw);
        if (!tx) continue;
        const date = normalizeDate(tx.date);
        if (!date) continue;
        const direction = tx.direction === "debit" || tx.direction === "credit" ? tx.direction : null;
        events.push({
          date,
          kind: "financial_transaction",
          description: toStringOrNull(tx.description) ?? "(transaction)",
          amount: toNumberOrNull(tx.amount),
          direction,
          source,
        });
      }
    } else if (agent.agent === "income") {
      const pp = getRecord(ex.pay_period);
      const start = normalizeDate(pp?.start_date);
      const end = normalizeDate(pp?.end_date);
      if (start) {
        events.push({
          date: start,
          kind: "paystub_period",
          description: `Pay period begins — ${toStringOrNull(ex.employer_name) ?? "unknown employer"}`,
          amount: toNumberOrNull(ex.gross_income),
          direction: null,
          source,
        });
      }
      if (end && end !== start) {
        events.push({
          date: end,
          kind: "paystub_period",
          description: `Pay period ends — ${toStringOrNull(ex.employer_name) ?? "unknown employer"}`,
          amount: toNumberOrNull(ex.net_income),
          direction: null,
          source,
        });
      }
      const taxYear = toStringOrNull(ex.tax_year);
      if (taxYear && /^\d{4}$/.test(taxYear)) {
        events.push({
          date: `${taxYear}-12-31`,
          kind: "tax_year",
          description: `Tax return for ${taxYear} (AGI: ${toNumberOrNull(ex.agi) ?? "?"}, total income: ${toNumberOrNull(ex.total_income) ?? "?"})`,
          amount: toNumberOrNull(ex.total_income),
          direction: null,
          source,
        });
      }
    } else if (agent.agent === "communications") {
      const dr = getRecord(ex.date_range);
      const start = normalizeDate(dr?.start);
      const end = normalizeDate(dr?.end);
      const platform = toStringOrNull(ex.platform) ?? "communication";
      if (start) {
        events.push({
          date: start,
          kind: "communication",
          description: `${platform}: ${toStringOrNull(ex.summary) ?? "communication begins"}`,
          amount: null,
          direction: null,
          source,
        });
      }
      if (end && end !== start) {
        events.push({
          date: end,
          kind: "communication",
          description: `${platform}: communication ends`,
          amount: null,
          direction: null,
          source,
        });
      }
      for (const exRaw of getArray(ex.flagged_excerpts)) {
        const fe = getRecord(exRaw);
        if (!fe) continue;
        const d = normalizeDate(fe.date);
        if (!d) continue;
        events.push({
          date: d,
          kind: "flagged_excerpt",
          description: `Flagged (${toStringOrNull(fe.flag_type) ?? "flag"}): "${toStringOrNull(fe.verbatim) ?? ""}"`,
          amount: null,
          direction: null,
          source,
        });
      }
    } else if (agent.agent === "medical") {
      const dr = getRecord(ex.date_range);
      const start = normalizeDate(dr?.start);
      const end = normalizeDate(dr?.end);
      const provider = toStringOrNull(ex.provider_name) ?? "medical provider";
      if (start) {
        events.push({
          date: start,
          kind: "medical_date_range",
          description: `${provider}: records begin`,
          amount: null,
          direction: null,
          source,
        });
      }
      if (end && end !== start) {
        events.push({
          date: end,
          kind: "medical_date_range",
          description: `${provider}: records end`,
          amount: null,
          direction: null,
          source,
        });
      }
    } else if (agent.agent === "asset-liability") {
      const kd = getRecord(ex.key_dates) ?? {};
      const itemType = toStringOrNull(ex.item_type) ?? "asset/liability";
      for (const [label, raw] of Object.entries(kd)) {
        const d = normalizeDate(raw);
        if (!d) continue;
        events.push({
          date: d,
          kind: "asset_liability_date",
          description: `${itemType} ${label}: ${toStringOrNull(ex.description) ?? ""}`.trim(),
          amount: toNumberOrNull(ex.current_value) ?? toNumberOrNull(ex.balance),
          direction: null,
          source,
        });
      }
    } else if (agent.agent === "documents") {
      for (const kdRaw of getArray(ex.key_dates)) {
        const kd = getRecord(kdRaw);
        if (!kd) continue;
        const d = normalizeDate(kd.date);
        if (!d) continue;
        events.push({
          date: d,
          kind: "document_date",
          description: `${toStringOrNull(kd.label) ?? "event"}: ${toStringOrNull(ex.description) ?? ""}`.trim(),
          amount: null,
          direction: null,
          source,
        });
      }
    }
  }

  events.sort((a, b) => {
    if (a.date !== b.date) return a.date.localeCompare(b.date);
    // Stable secondary sort: by source request_id then filename
    if (a.source.request_id !== b.source.request_id) {
      return a.source.request_id.localeCompare(b.source.request_id);
    }
    return a.source.filename.localeCompare(b.source.filename);
  });
  return events;
}

// ---------------------------------------------------------------------------
// Flags markdown
// ---------------------------------------------------------------------------

function buildFlagsMarkdown(args: {
  matter: Tier2Matter;
  picture: Tier2FinancialPicture;
  extracts: Tier1Extract[];
}): string {
  const { matter, picture, extracts } = args;
  const lines: string[] = [];
  lines.push(`# Tier 2 Flags and Gaps — ${matter.case_name}`);
  lines.push("");
  lines.push(`Generated: ${picture.generated_at}`);
  lines.push("");

  // Privilege-flag containment note: these should never appear on received
  // tracks. If one does, the pipeline is misconfigured. We surface it.
  const rogueFlags: Array<{ request_id: string; filename: string; basis: string | null }> = [];
  for (const ex of extracts) {
    if (ex.track !== "rfp_received") continue;
    for (const f of ex.files) {
      if (f.consolidated_privilege.flagged) {
        rogueFlags.push({
          request_id: ex.request_id,
          filename: f.filename,
          basis: f.consolidated_privilege.basis,
        });
      }
    }
  }

  lines.push(`## Gaps`);
  lines.push("");
  if (picture.gaps.length === 0) {
    lines.push("_No gaps detected._");
  } else {
    for (const g of picture.gaps) {
      lines.push(`- **${g.kind}:** ${g.description}`);
    }
  }
  lines.push("");

  lines.push(`## Agent-flagged items`);
  lines.push("");
  let agentFlagCount = 0;
  for (const { requestId, file, agent } of walkAgents(extracts)) {
    const ex = agent.extraction;
    const commsFlags = getRecord(ex.flags);
    if (agent.agent === "communications" && commsFlags) {
      const anyFlag = ["threats", "admissions", "contradictions", "parenting_references", "financial_disclosures"]
        .filter((k) => commsFlags[k] === true);
      if (anyFlag.length > 0) {
        agentFlagCount++;
        lines.push(`- **communications** (${requestId} / ${file.filename}): ${anyFlag.join(", ")}`);
        for (const fe of getArray(ex.flagged_excerpts)) {
          const r = getRecord(fe);
          if (!r) continue;
          const dateStr = toStringOrNull(r.date) ? ` (${normalizeDate(r.date) ?? r.date})` : "";
          lines.push(`    - ${toStringOrNull(r.flag_type) ?? "flag"}${dateStr}: "${toStringOrNull(r.verbatim) ?? ""}"`);
        }
      }
    }
    if (agent.agent === "medical" && commsFlags) {
      const anyFlag = ["custody_relevance", "fitness_relevance", "mental_health_noted", "substance_use_noted"]
        .filter((k) => commsFlags[k] === true);
      if (anyFlag.length > 0) {
        agentFlagCount++;
        lines.push(`- **medical** (${requestId} / ${file.filename}): ${anyFlag.join(", ")}`);
        const notes = toStringOrNull(ex.flag_notes);
        if (notes) lines.push(`    - ${notes}`);
      }
    }
    if (agent.agent === "evidence" && commsFlags) {
      const anyFlag = ["children_depicted", "property_depicted", "parties_depicted", "date_inconsistencies"]
        .filter((k) => commsFlags[k] === true);
      if (anyFlag.length > 0) {
        agentFlagCount++;
        lines.push(`- **evidence** (${requestId} / ${file.filename}): ${anyFlag.join(", ")}`);
      }
    }
    if (agent.agent === "financial") {
      for (const n of getArray(ex.notable_items)) {
        const s = typeof n === "string" ? n : null;
        if (s) {
          agentFlagCount++;
          lines.push(`- **financial notable** (${requestId} / ${file.filename}): ${s}`);
        }
      }
    }
  }
  if (agentFlagCount === 0) lines.push("_No agent-level flags raised._");
  lines.push("");

  if (rogueFlags.length > 0) {
    lines.push(`## Privilege-flag anomalies (received track)`);
    lines.push("");
    lines.push(
      "Privilege flags should never appear on received-track documents. If any are shown, the pipeline configuration needs review.",
    );
    lines.push("");
    for (const rf of rogueFlags) {
      lines.push(`- ${rf.request_id} / ${rf.filename} — basis: ${rf.basis ?? "(none)"}`);
    }
    lines.push("");
  }

  return lines.join("\n") + "\n";
}

// ---------------------------------------------------------------------------
// Summary markdown
// ---------------------------------------------------------------------------

function fmtMoney(n: number | null): string {
  if (n === null) return "—";
  return n.toLocaleString("en-US", { style: "currency", currency: "USD" });
}

function buildSummaryMarkdown(args: {
  matter: Tier2Matter;
  picture: Tier2FinancialPicture;
  timeline: Tier2Timeline;
  extracts: Tier1Extract[];
}): string {
  const { matter, picture, timeline, extracts } = args;
  const lines: string[] = [];
  lines.push(`# Tier 2 Summary — ${matter.case_name}`);
  lines.push("");
  lines.push(`Client: ${matter.client_name}`);
  lines.push(`Matter: ${matter.matter_id}`);
  lines.push(`Generated: ${picture.generated_at}`);
  lines.push("");

  const requestCount = extracts.length;
  const fileCount = extracts.reduce((n, e) => n + e.files.length, 0);
  lines.push(`## Production scope`);
  lines.push("");
  lines.push(`- RFP-Received requests aggregated: ${requestCount}`);
  lines.push(`- Files reviewed across all requests: ${fileCount}`);
  lines.push("");

  lines.push(`## Income`);
  lines.push("");
  if (picture.income_sources.length === 0) {
    lines.push("_No income evidence produced._");
  } else {
    for (const src of picture.income_sources) {
      const label = src.employer_name ?? (src.tax_year ? `Tax year ${src.tax_year}` : "Unspecified source");
      lines.push(`### ${label}`);
      if (src.periods.length > 0) {
        const totalGross = src.periods
          .map((p) => p.gross_income)
          .filter((v): v is number => v !== null)
          .reduce((a, b) => a + b, 0);
        const latestYtd = src.periods
          .map((p) => p.ytd_gross)
          .filter((v): v is number => v !== null)
          .pop();
        lines.push(`- Paystub periods: ${src.periods.length}`);
        lines.push(`- Sum of paystub gross income: ${fmtMoney(totalGross)}`);
        if (latestYtd !== undefined) {
          lines.push(`- Latest paystub YTD gross: ${fmtMoney(latestYtd)}`);
        }
      }
      if (src.returns.length > 0) {
        for (const r of src.returns) {
          lines.push(
            `- Tax return ${r.tax_year ?? "?"}: AGI ${fmtMoney(r.agi)}, total income ${fmtMoney(r.total_income)}, filing ${r.filing_status ?? "?"}`,
          );
        }
      }
      if (src.retirement.length > 0) {
        for (const r of src.retirement) {
          lines.push(
            `- Retirement (${r.plan_type ?? "?"}): balance ${fmtMoney(r.account_balance)}, contribution ${r.contribution_rate ?? "?"}`,
          );
        }
      }
      lines.push("");
    }
  }

  lines.push(`## Accounts`);
  lines.push("");
  if (picture.accounts.length === 0) {
    lines.push("_No account statements produced._");
  } else {
    for (const acct of picture.accounts) {
      const name = `${acct.institution_name ?? "(unknown institution)"} •••${acct.account_number_last4 ?? "?"}`;
      lines.push(
        `- **${name}** (${acct.account_type ?? "?"}) — ${acct.statement_periods.length} statement period(s); latest known balance ${fmtMoney(acct.latest_known_balance)} as of ${acct.latest_balance_date ?? "?"}`,
      );
    }
  }
  lines.push("");

  lines.push(`## Assets`);
  lines.push("");
  if (picture.assets.length === 0) {
    lines.push("_No assets produced._");
  } else {
    for (const a of picture.assets) {
      lines.push(
        `- ${a.item_type ?? "asset"} — ${a.description ?? "(no description)"}; value ${fmtMoney(a.current_value)}${a.institution ? ` [${a.institution}]` : ""}`,
      );
    }
  }
  lines.push("");

  lines.push(`## Liabilities`);
  lines.push("");
  if (picture.liabilities.length === 0) {
    lines.push("_No liabilities produced._");
  } else {
    for (const l of picture.liabilities) {
      lines.push(
        `- ${l.item_type ?? "liability"} — ${l.description ?? "(no description)"}; balance ${fmtMoney(l.balance)}${l.institution ? ` [${l.institution}]` : ""}`,
      );
    }
  }
  lines.push("");

  if (picture.insurance.length > 0) {
    lines.push(`## Insurance`);
    lines.push("");
    for (const i of picture.insurance) {
      lines.push(
        `- ${i.item_type ?? "policy"} — ${i.description ?? "(no description)"}${i.institution ? ` [${i.institution}]` : ""}`,
      );
    }
    lines.push("");
  }

  lines.push(`## Gaps and follow-up`);
  lines.push("");
  if (picture.gaps.length === 0) {
    lines.push("_No gaps detected in this production._");
  } else {
    for (const g of picture.gaps) {
      lines.push(`- ${g.description}`);
    }
  }
  lines.push("");

  lines.push(`## Timeline`);
  lines.push("");
  lines.push(`Events reconstructed: ${timeline.events.length}. See \`tier2-timeline.json\` for the full chronology.`);
  if (timeline.events.length > 0) {
    const first = timeline.events[0];
    const last = timeline.events[timeline.events.length - 1];
    lines.push(`Earliest event: ${first.date}. Latest event: ${last.date}.`);
  }
  lines.push("");

  lines.push(
    `Additional inconsistencies and agent-raised flags are detailed in \`tier2-flags.md\`.`,
  );
  lines.push("");

  return lines.join("\n") + "\n";
}

// ---------------------------------------------------------------------------
// Entry point
// ---------------------------------------------------------------------------

export function runAggregation(input: Tier2AggregationInput): Tier2AggregationResult {
  const generatedAt = (input.nowIso ?? nowIsoDefault)();

  const accounts = aggregateAccounts(input.tier1Extracts);
  const income_sources = aggregateIncome(input.tier1Extracts);
  const { assets, liabilities, insurance } = aggregateAssetsLiabilities(input.tier1Extracts);

  const gaps: Tier2Gap[] = [
    ...detectStatementGaps(accounts),
    ...detectReferencedButNotProducedAccounts(input.tier1Extracts, accounts),
    ...detectEmptyRequests(input.tier1Extracts),
  ];

  const financialPicture: Tier2FinancialPicture = {
    generated_at: generatedAt,
    matter: input.matter,
    income_sources,
    accounts,
    assets,
    liabilities,
    insurance,
    gaps,
  };

  const timeline: Tier2Timeline = {
    generated_at: generatedAt,
    matter: input.matter,
    events: buildTimelineEvents(input.tier1Extracts),
  };

  const flagsMarkdown = buildFlagsMarkdown({
    matter: input.matter,
    picture: financialPicture,
    extracts: input.tier1Extracts,
  });

  const summaryMarkdown = buildSummaryMarkdown({
    matter: input.matter,
    picture: financialPicture,
    timeline,
    extracts: input.tier1Extracts,
  });

  return { financialPicture, timeline, flagsMarkdown, summaryMarkdown };
}
