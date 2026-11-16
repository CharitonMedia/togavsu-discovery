/**
 * Discovery flags on a matter (red chips on the matter header and the matters
 * list). Computed from state, never stored: ONE SQL expression, used by both
 * places; the flag rules live here only.
 *
 *   Client completed: review        client submitted, no "Firm review done" yet
 *   Erin reviewed: attorney review  firm review done, no "Attorney approved" yet
 *   (approved: no flag; the set is `ready`)
 *   Client supplement: review       a client supplement with reviewed_at NULL
 */
import type { Pool, PoolClient } from "pg";
import { pool } from "@/lib/db";

export const CLIENT_COMPLETED_FLAG = "Client completed: review";
export const FIRM_REVIEWED_FLAG = "Erin reviewed: attorney review";
export const CLIENT_SUPPLEMENT_FLAG = "Client supplement: review";

/**
 * A `text[]` SQL expression of flag labels for the matter whose id is
 * `matterIdExpr` (a column reference such as `m.id` or a `$1` placeholder;
 * code constants only, never user input).
 */
export function matterDiscoveryFlagsSql(matterIdExpr: string): string {
  return `ARRAY_REMOVE(ARRAY[
    CASE WHEN EXISTS (
      SELECT 1 FROM discovery_sets ds
       WHERE ds.matter_id = ${matterIdExpr}
         AND ds.set_type = 'questions_to_client'
         AND ds.status = 'submitted'
         AND ds.firm_review_done_at IS NULL
    ) THEN '${CLIENT_COMPLETED_FLAG}' END,
    CASE WHEN EXISTS (
      SELECT 1 FROM discovery_sets ds
       WHERE ds.matter_id = ${matterIdExpr}
         AND ds.set_type = 'questions_to_client'
         AND ds.firm_review_done_at IS NOT NULL
         AND ds.attorney_approved_at IS NULL
    ) THEN '${FIRM_REVIEWED_FLAG}' END,
    CASE WHEN EXISTS (
      SELECT 1 FROM discovery_supplements s
        JOIN discovery_sets ds ON ds.id = s.discovery_set_id
       WHERE ds.matter_id = ${matterIdExpr}
         AND s.reviewed_at IS NULL
    ) THEN '${CLIENT_SUPPLEMENT_FLAG}' END
  ], NULL)`;
}

type Queryable = Pick<Pool | PoolClient, "query">;

export async function getMatterDiscoveryFlags(
  matterId: string,
  q: Queryable = pool,
): Promise<string[]> {
  const { rows } = await q.query(`SELECT ${matterDiscoveryFlagsSql("$1::uuid")} AS flags`, [matterId]);
  return (rows[0]?.flags as string[] | undefined) ?? [];
}
