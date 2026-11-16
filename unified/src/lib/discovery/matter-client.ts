/**
 * Resolve the client (contact) on a matter, v3-style.
 *
 * The legacy app had matters.clientId -> clients; in v3 the client is the
 * contact linked through matter_parties with role "client". Used by the
 * discovery routes for client name/email in notifications and exports.
 */

import { and, eq } from "drizzle-orm";
import { db } from "@/lib/db";
import { contacts, matterParties } from "@/lib/schema";

export interface MatterClient {
  contactId: string;
  fullName: string;
  email: string | null;
}

export async function getMatterClient(matterId: string): Promise<MatterClient | null> {
  const [row] = await db
    .select({
      contactId: contacts.id,
      fullName: contacts.fullName,
      email: contacts.email,
    })
    .from(matterParties)
    .innerJoin(contacts, eq(contacts.id, matterParties.contactId))
    .where(and(eq(matterParties.matterId, matterId), eq(matterParties.role, "client")))
    .limit(1);

  return row ?? null;
}
