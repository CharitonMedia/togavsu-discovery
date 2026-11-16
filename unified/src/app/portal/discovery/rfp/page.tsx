import { redirect } from "next/navigation";
import Link from "next/link";
import { and, eq, inArray, sql } from "drizzle-orm";
import { db } from "@/db";
import { matterParties, rfpMatters as rfpMattersTable, rfpRequests } from "@/db/schema";
import { getPortalSession } from "@/lib/portal/session";
import { getActiveMatter, listClientMatters } from "@/lib/portal/matter";
import { PortalChrome } from "@/components/portal/PortalChrome";
import { Breadcrumb } from "@/components/portal/Breadcrumb";

export const dynamic = "force-dynamic";

interface RfpMatterItem {
  id: string;
  caseName: string;
  clientName: string;
  requestCounts: { pending: number; confirmed: number; total: number };
}

export default async function RfpMatterListPage() {
  const session = await getPortalSession();
  if (!session) redirect("/sign-in");

  const allMatters = await listClientMatters(session.contact.id);
  const active = allMatters.length > 0 ? await getActiveMatter(session.contact.id) : null;
  if (!active) redirect("/access-ended");

  // Resolve RFP matters directly (same logic as GET /api/portal/discovery/rfp/matters).
  const roles = await db
    .select({ matterId: matterParties.matterId })
    .from(matterParties)
    .where(
      and(
        eq(matterParties.contactId, session.contact.id),
        eq(matterParties.role, "client"),
      ),
    );

  let rfpMatters: RfpMatterItem[] = [];
  if (roles.length > 0) {
    const rfps = await db
      .select()
      .from(rfpMattersTable)
      .where(inArray(rfpMattersTable.matterId, roles.map((r) => r.matterId)));

    if (rfps.length > 0) {
      const counts = await db
        .select({
          rfpMatterId: rfpRequests.rfpMatterId,
          status: rfpRequests.status,
          count: sql<number>`count(*)::int`,
        })
        .from(rfpRequests)
        .where(
          and(
            inArray(rfpRequests.rfpMatterId, rfps.map((r) => r.id)),
            eq(rfpRequests.track, "rfp_served"),
          ),
        )
        .groupBy(rfpRequests.rfpMatterId, rfpRequests.status);

      const countMap = new Map<string, { pending: number; confirmed: number; total: number }>();
      for (const r of rfps) countMap.set(r.id, { pending: 0, confirmed: 0, total: 0 });
      for (const row of counts) {
        const entry = countMap.get(row.rfpMatterId)!;
        entry.total += row.count;
        if (row.status === "incomplete") entry.pending += row.count;
        else entry.confirmed += row.count;
      }

      rfpMatters = rfps.map((r) => ({
        id: r.id,
        caseName: r.caseName,
        clientName: r.clientName,
        requestCounts: countMap.get(r.id) ?? { pending: 0, confirmed: 0, total: 0 },
      }));
    }
  }

  // If exactly one matter, redirect straight to its request list
  if (rfpMatters.length === 1) {
    redirect(`/discovery/rfp/${rfpMatters[0].id}`);
  }

  return (
    <PortalChrome matters={allMatters} activeMatterId={active.id}>
      <div className="p-6 md:p-9">
        <Breadcrumb
          trail={[
            { label: "Dashboard", href: "/dashboard" },
            { label: "Discovery", href: "/discovery" },
            { label: "Requests for Production" },
          ]}
        />

        <div className="mb-7">
          <p className="font-display m-0 mb-1 text-[22px] font-medium text-stone-950">
            Requests for Production
          </p>
          <p className="m-0 text-[13px] text-stone-600">
            Select a matter to respond to its pending discovery requests.
          </p>
        </div>

        {rfpMatters.length === 0 ? (
          <p className="text-[14px] text-stone-600">
            No discovery requests are active on your matters.
          </p>
        ) : (
          <div className="space-y-4">
            {rfpMatters.map((r) => (
              <Link
                key={r.id}
                href={`/discovery/rfp/${r.id}`}
                className="block rounded-lg border border-stone-200 bg-white p-6 shadow-sm transition-colors hover:border-stone-400"
              >
                <div className="flex items-center justify-between gap-4">
                  <div className="min-w-0">
                    <p className="text-[15px] font-medium text-stone-950">{r.caseName}</p>
                    <p className="mt-0.5 text-[13px] text-stone-600">{r.clientName}</p>
                  </div>
                  <div className="flex shrink-0 gap-2">
                    {r.requestCounts.pending > 0 && (
                      <span className="inline-flex items-center rounded bg-amber-50 px-2.5 py-1 text-xs font-medium text-amber-800">
                        {r.requestCounts.pending} pending
                      </span>
                    )}
                    {r.requestCounts.confirmed > 0 && (
                      <span className="inline-flex items-center rounded bg-green-50 px-2.5 py-1 text-xs font-medium text-green-800">
                        {r.requestCounts.confirmed} confirmed
                      </span>
                    )}
                    <span className="inline-flex items-center rounded bg-stone-100 px-2.5 py-1 text-xs font-medium text-stone-700">
                      {r.requestCounts.total} total
                    </span>
                  </div>
                </div>
              </Link>
            ))}
          </div>
        )}
      </div>
    </PortalChrome>
  );
}
