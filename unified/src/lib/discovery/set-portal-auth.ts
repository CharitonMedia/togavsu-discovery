/**
 * Shared helpers for the client-facing Discovery Sets portal routes.
 *
 * Identity model matches rfp-portal-auth.ts: the better-auth user linked to a
 * `contacts` row, with matter access through `matter_parties` role "client".
 * Ownership is resolved from the set's matter, so routes are portal-scoped
 * (no matterId in the URL) — PRD-discovery-port P1-1 namespace consolidation.
 */

import { and, eq } from "drizzle-orm";
import { db } from "@/db";
import { matterParties } from "@/db/schema";
import { discoverySets } from "@/db/schema";
import { isMatterPortalAccessible } from "@/lib/portal/matter";

/**
 * Statuses a client may see; everything earlier is staff-only (P1-3 gate).
 * `ready` (attorney approved, Stage 4) stays visible read-only so the client can
 * still supplement once the response is served.
 */
export const CLIENT_VISIBLE_STATUSES = ["sent_to_client", "in_progress", "submitted", "ready"];

/** Client-side done: answers locked (submitted, then attorney approved = ready). */
export const CLIENT_LOCKED_STATUSES = ["submitted", "ready"];

/** Statuses in which the client may still edit answers / upload files. */
export const CLIENT_EDITABLE_STATUSES = ["sent_to_client", "in_progress"];

/**
 * Resolve a discovery set the authenticated client is authorized to see.
 * Returns null for not-found, not-owned, or not-yet-released sets (callers
 * return 404 in all three cases — no existence leak).
 */
export async function loadDiscoverySetForClient(
  contactId: string,
  setId: string,
): Promise<typeof discoverySets.$inferSelect | null> {
  const [set] = await db
    .select()
    .from(discoverySets)
    .where(eq(discoverySets.id, setId));
  if (!set) return null;

  const [party] = await db
    .select({ id: matterParties.id })
    .from(matterParties)
    .where(
      and(
        eq(matterParties.matterId, set.matterId),
        eq(matterParties.contactId, contactId),
        eq(matterParties.role, "client"),
      ),
    );
  if (!party) return null;

  if (!CLIENT_VISIBLE_STATUSES.includes(set.status)) return null;

  // C2: an expired matter's discovery sets must not be deep-linkable.
  if (!(await isMatterPortalAccessible(set.matterId))) return null;

  return set;
}

/**
 * Duty to supplement (Rule 56.01(e)): open once the client submitted AND staff
 * marked the response served. Supplements never touch the original answer.
 */
export function canSupplement(set: { status: string; responseServedAt: Date | null }): boolean {
  return CLIENT_LOCKED_STATUSES.includes(set.status) && set.responseServedAt != null;
}

/** Client-safe projection of a set — never expose analysis/objection data. */
export function clientSetShape(set: typeof discoverySets.$inferSelect) {
  return {
    id: set.id,
    matterId: set.matterId,
    documentTitle: set.documentTitle,
    discoveryType: set.discoveryType,
    responseDeadline: set.responseDeadline,
    status: set.status,
    clientSubmittedAt: set.clientSubmittedAt,
    // Client-facing text from the served document (staff may edit it in review).
    extractedInstructions: set.extractedInstructions,
    extractedDefinitions: set.extractedDefinitions,
    responseServedAt: set.responseServedAt,
    canSupplement: canSupplement(set),
  };
}
