/**
 * API auth for the discovery module (and the inference settings routes).
 *
 * Two callers are allowed: an active staff user with a session, or an agent
 * presenting `Authorization: Bearer $DISCOVERY_AGENT_TOKEN` (PRD-rogs-rfp
 * ground rule 3). middleware.ts lets Bearer requests on /api/* through without
 * a session cookie; this is where the token is actually checked.
 *
 * The agent acts with role "attorney" (it may run every discovery action,
 * including approvals and export). Rows that record who did something get
 * `actorLabel` ("agent" for the token caller).
 *
 *   const gate = await requireDiscoveryApi();
 *   if ("response" in gate) return gate.response;
 *   const { role, staff, actorLabel } = gate;   // staff is null for the agent
 */

import { timingSafeEqual } from "node:crypto";
import { headers } from "next/headers";
import { NextResponse } from "next/server";
import { and, eq } from "drizzle-orm";
import { db } from "@/lib/db";
import { staff } from "@/lib/schema";
import { requireStaffApi, requireAdminApi } from "@/lib/auth-guard";

type StaffRow = typeof staff.$inferSelect;

export type DiscoveryActor = {
  staff: StaffRow | null;
  role: string;
  agent: boolean;
  /** staff id, or "agent" for the token caller */
  actorLabel: string;
};

export async function getApiStaffRole(authUserId: string): Promise<string | null> {
  const rows = await db
    .select({ role: staff.role })
    .from(staff)
    .where(and(eq(staff.authUserId, authUserId), eq(staff.active, true)))
    .limit(1);
  return rows[0]?.role ?? null;
}

/** True when the request carries the configured agent token. Unset token = agent access off. */
export async function isAgentRequest(): Promise<boolean> {
  const expected = process.env.DISCOVERY_AGENT_TOKEN;
  if (!expected) return false;
  const header = (await headers()).get("authorization") ?? "";
  if (!header.startsWith("Bearer ")) return false;
  const got = Buffer.from(header.slice(7).trim());
  const want = Buffer.from(expected);
  return got.length === want.length && timingSafeEqual(got, want);
}

const AGENT: DiscoveryActor = { staff: null, role: "attorney", agent: true, actorLabel: "agent" };

async function gateWith(
  staffGate: typeof requireStaffApi,
): Promise<DiscoveryActor | { response: NextResponse }> {
  if (await isAgentRequest()) return AGENT;
  const gate = await staffGate();
  if ("response" in gate) return gate;
  return { staff: gate.staff, role: gate.staff.role, agent: false, actorLabel: gate.staff.id };
}

/** Active staff session or agent token. */
export function requireDiscoveryApi() {
  return gateWith(requireStaffApi);
}

/** Admin staff session or agent token (Settings writes). */
export function requireAdminOrAgentApi() {
  return gateWith(requireAdminApi);
}
