/**
 * Shared helpers for Track A (client-facing) RFP portal API routes.
 * Centralizes session + ownership checks so each route stays lean.
 *
 * v3 port: client identity is the better-auth user linked to a `contacts`
 * row (contacts.auth_user_id), and matter access flows through
 * `matter_parties` with role "client" — the same model the v3 client portal
 * uses (nolan-pms-client-portal src/lib/portal/session.ts + matter.ts).
 * The legacy `clients` table / matters.clientId model is gone.
 */

import { headers } from "next/headers";
import { and, eq } from "drizzle-orm";
import { randomBytes } from "crypto";
import { auth } from "@/lib/auth";
import { db } from "@/lib/db";
import { contacts, matterParties } from "@/lib/schema";
import { rfpMatters, rfpRequests, rfpSessions } from "@/lib/schema";

export interface AuthedClientContext {
  userId: string;
  userEmail: string;
  contactId: string;
}

/**
 * Resolve the authenticated client (portal user linked to a `contacts` row).
 * Returns null for unauthenticated requests; callers distinguish "no contact
 * row" (403) from "no session" (401).
 */
export async function getAuthedClient(): Promise<
  | { ok: true; ctx: AuthedClientContext }
  | { ok: false; status: 401 | 403 }
> {
  const session = await auth.api.getSession({ headers: await headers() });
  if (!session) return { ok: false, status: 401 };

  const [contact] = await db
    .select({ id: contacts.id })
    .from(contacts)
    .where(eq(contacts.authUserId, session.user.id));

  if (!contact) return { ok: false, status: 403 };

  return {
    ok: true,
    ctx: {
      userId: session.user.id,
      userEmail: session.user.email,
      contactId: contact.id,
    },
  };
}

/**
 * Confirm the authenticated client is authorized to see this rfp_matter.
 * Link: rfp_matters.matterId -> matter_parties (contactId, role "client").
 */
export async function loadRfpMatterForClient(
  contactId: string,
  rfpMatterId: string,
): Promise<typeof rfpMatters.$inferSelect | null> {
  const [rfp] = await db
    .select()
    .from(rfpMatters)
    .where(eq(rfpMatters.id, rfpMatterId));
  if (!rfp) return null;

  const [party] = await db
    .select({ id: matterParties.id })
    .from(matterParties)
    .where(
      and(
        eq(matterParties.matterId, rfp.matterId),
        eq(matterParties.contactId, contactId),
        eq(matterParties.role, "client"),
      ),
    );
  if (!party) return null;

  return rfp;
}

/**
 * Resolve an rfp_request row together with its owning rfp_matter, verifying
 * the authenticated client is authorized. Returns null for not-found /
 * not-authorized (callers should return 404 in either case).
 */
export async function loadRfpRequestForClient(
  contactId: string,
  rfpRequestId: string,
): Promise<
  | {
      request: typeof rfpRequests.$inferSelect;
      matter: typeof rfpMatters.$inferSelect;
    }
  | null
> {
  const [req] = await db
    .select()
    .from(rfpRequests)
    .where(eq(rfpRequests.id, rfpRequestId));
  if (!req) return null;

  const matter = await loadRfpMatterForClient(contactId, req.rfpMatterId);
  if (!matter) return null;

  return { request: req, matter };
}

/**
 * Fetch the (requestId, clientUserId) session row, creating it if absent.
 * The sessionToken is a random opaque string — not currently used for
 * authorization (auth comes from the portal session) but recorded for audit.
 */
export async function getOrCreateSession(
  rfpRequestId: string,
  clientUserId: string,
): Promise<typeof rfpSessions.$inferSelect> {
  const [existing] = await db
    .select()
    .from(rfpSessions)
    .where(
      and(
        eq(rfpSessions.rfpRequestId, rfpRequestId),
        eq(rfpSessions.clientUserId, clientUserId),
      ),
    );
  if (existing) return existing;

  const [created] = await db
    .insert(rfpSessions)
    .values({
      rfpRequestId,
      clientUserId,
      inProgressUploads: [],
      sessionToken: randomBytes(32).toString("hex"),
    })
    .returning();
  return created;
}

export interface InProgressUpload {
  filename: string;
  uploadedAt: string;
  aiResponsivenessCheck: {
    assessment: string;
    notes: string;
    checkedAt: string;
  };
}
