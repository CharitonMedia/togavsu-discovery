/**
 * Caption + firm identity for outgoing discovery pleadings (PRD-rogs-rfp
 * section 8). One source for the response export (Stage 5), the motion to
 * compel and the Golden Rule letter (Stage 6).
 *
 * Reads the matter (case_number, court_type, county_slug, client_position,
 * opposing_party jsonb), matter_parties (opposing_party, opposing_counsel),
 * the client via getMatterClient, and the firm identity from firm_settings.
 * Nothing about the firm is hardcoded here.
 */

import { pool } from "@/lib/db";
import { getFirmSettings } from "@/lib/firm-settings";
import { getMatterClient } from "@/lib/discovery/matter-client";
import { getMissouriCountyLabel, isMissouriCountySlug } from "@/config/counties/missouri";

export type PartyRole = "Petitioner" | "Respondent" | "Plaintiff" | "Defendant";

export type CaptionData = {
  courtLine: string;
  county: string | null;
  caseNumber: string | null;
  clientName: string;
  clientRole: PartyRole | null;
  opposingName: string | null;
  opposingRole: PartyRole | null;
  opposingCounsel: { name: string; address: string | null; email: string | null } | null;
  firm: {
    name: string;
    attorney: string;
    barNumber: string;
    address: string;
    phone: string;
    fax: string | null;
    email: string;
  };
};

const ROLE_BY_POSITION: Record<string, PartyRole> = {
  petitioner: "Petitioner",
  respondent: "Respondent",
  plaintiff: "Plaintiff",
  defendant: "Defendant",
};

const COUNTERPART: Record<PartyRole, PartyRole> = {
  Petitioner: "Respondent",
  Respondent: "Petitioner",
  Plaintiff: "Defendant",
  Defendant: "Plaintiff",
};

/** matters.client_position -> caption label; null when unset or unknown. */
export function roleFromPosition(position: string | null | undefined): PartyRole | null {
  return (position && ROLE_BY_POSITION[position.toLowerCase()]) || null;
}

export function opposingRoleOf(role: PartyRole | null): PartyRole | null {
  return role ? COUNTERPART[role] : null;
}

export function countyLabel(slug: string | null | undefined): string | null {
  if (!slug) return null;
  if (isMissouriCountySlug(slug)) return getMissouriCountyLabel(slug);
  return slug.replace(/[-_]+/g, " ").replace(/\b\w/g, (c) => c.toUpperCase());
}

/** Court-type words for "IN THE <x> COURT OF" (DocForge token matter_court_type). */
export function courtTypeWords(courtType: string | null | undefined): string {
  if (courtType === "associate") return "ASSOCIATE CIRCUIT";
  if (courtType === "municipal") return "MUNICIPAL";
  return "CIRCUIT";
}

/** "IN THE CIRCUIT COURT OF ADAIR COUNTY, MISSOURI" (juvenile adds ", JUVENILE DIVISION"). */
export function courtLineFor(courtType: string | null | undefined, county: string | null): string {
  const c = (county ?? "________").toUpperCase();
  const line = `IN THE ${courtTypeWords(courtType)} COURT OF ${c} COUNTY, MISSOURI`;
  return courtType === "juvenile" ? `${line}, JUVENILE DIVISION` : line;
}

function joinAddress(parts: {
  line1?: string | null;
  line2?: string | null;
  city?: string | null;
  state?: string | null;
  zip?: string | null;
}): string | null {
  const cityLine = [parts.city, [parts.state, parts.zip].filter(Boolean).join(" ")].filter(Boolean).join(", ");
  const lines = [parts.line1, parts.line2, cityLine].map((s) => (s ?? "").trim()).filter(Boolean);
  return lines.length ? lines.join("\n") : null;
}

/**
 * Optional `positionOverride` lets an export supply the client's position for
 * one document when matters.client_position is NULL (never defaulted).
 */
export async function getCaptionData(matterId: string, positionOverride?: string | null): Promise<CaptionData> {
  const { rows } = await pool.query(
    `SELECT name, case_number, court_type, county_slug, client_position, opposing_party
       FROM matters WHERE id = $1`,
    [matterId],
  );
  const m = rows[0];
  if (!m) throw new Error(`matter ${matterId} not found`);

  const parties = await pool.query(
    `SELECT mp.role, c.full_name, c.email,
            COALESCE(mp.service_address_line_1, c.address_line_1) AS line1,
            CASE WHEN mp.service_address_line_1 IS NOT NULL THEN mp.service_address_line_2 ELSE c.address_line_2 END AS line2,
            COALESCE(mp.service_city, c.city) AS city,
            COALESCE(mp.service_state_code, c.state_code) AS state,
            COALESCE(mp.service_zip, c.zip) AS zip
       FROM matter_parties mp JOIN contacts c ON c.id = mp.contact_id
      WHERE mp.matter_id = $1 AND mp.role IN ('opposing_party', 'opposing_counsel')
      ORDER BY mp.is_primary DESC, mp.created_at ASC`,
    [matterId],
  );
  const opp = parties.rows.find((r) => r.role === "opposing_party");
  const counsel = parties.rows.find((r) => r.role === "opposing_counsel");

  const client = await getMatterClient(matterId);
  const firm = await getFirmSettings();
  const county = countyLabel(m.county_slug);
  const clientRole = roleFromPosition(positionOverride ?? m.client_position);
  const oppJson = (m.opposing_party ?? null) as { full_name?: string } | null;

  return {
    courtLine: courtLineFor(m.court_type, county),
    county,
    caseNumber: m.case_number || null,
    clientName: client?.fullName || m.name,
    clientRole,
    opposingName: opp?.full_name || oppJson?.full_name?.trim() || null,
    opposingRole: opposingRoleOf(clientRole),
    opposingCounsel: counsel
      ? { name: counsel.full_name, address: joinAddress(counsel), email: counsel.email || null }
      : null,
    firm: {
      name: firm.firmName,
      attorney: firm.attorneyName,
      barNumber: firm.barNumberMo,
      address: joinAddress({
        line1: firm.addressLine1,
        line2: firm.addressLine2,
        city: firm.city,
        state: firm.stateCode,
        zip: firm.zip,
      }) ?? "",
      phone: firm.phone,
      fax: firm.fax || null,
      email: firm.email,
    },
  };
}
