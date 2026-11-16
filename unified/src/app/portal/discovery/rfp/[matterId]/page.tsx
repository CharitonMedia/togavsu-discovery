import { redirect } from "next/navigation";
import Link from "next/link";
import { and, asc, eq } from "drizzle-orm";
import { db } from "@/db";
import { rfpRequests } from "@/db/schema";
import { loadRfpMatterForClient } from "@/lib/discovery/rfp-portal-auth";
import { getPortalSession } from "@/lib/portal/session";
import { getActiveMatter, listClientMatters } from "@/lib/portal/matter";
import { PortalChrome } from "@/components/portal/PortalChrome";
import { Breadcrumb } from "@/components/portal/Breadcrumb";

export const dynamic = "force-dynamic";

interface RfpRequestItem {
  id: string;
  requestId: string;
  status: string;
  requestText: string | null;
  lastUpdated: string;
}

function statusBadge(status: string): { label: string; classes: string } {
  switch (status) {
    case "incomplete":
      return { label: "Needs response", classes: "bg-amber-50 text-amber-800" };
    case "client-confirmed":
      return { label: "Submitted", classes: "bg-green-50 text-green-800" };
    case "firm-review":
      return { label: "Firm review", classes: "bg-stone-100 text-stone-700" };
    case "approved":
      return { label: "Approved", classes: "bg-green-50 text-green-800" };
    case "produced":
      return { label: "Produced", classes: "bg-green-50 text-green-800" };
    default:
      return { label: status, classes: "bg-stone-100 text-stone-700" };
  }
}

export default async function RfpMatterDetailPage({
  params,
}: {
  params: Promise<{ matterId: string }>;
}) {
  const { matterId } = await params;

  const session = await getPortalSession();
  if (!session) redirect("/sign-in");

  const allMatters = await listClientMatters(session.contact.id);
  const active = allMatters.length > 0 ? await getActiveMatter(session.contact.id) : null;
  if (!active) redirect("/access-ended");

  // Resolve the rfp matter with ownership check, then its served-track requests
  // (same logic as GET /api/portal/discovery/rfp/matters/[matterId]/requests).
  const rfpMatter = await loadRfpMatterForClient(session.contact.id, matterId);
  if (!rfpMatter) redirect("/access-ended");

  const rows = await db
    .select()
    .from(rfpRequests)
    .where(
      and(
        eq(rfpRequests.rfpMatterId, rfpMatter.id),
        eq(rfpRequests.track, "rfp_served"),
      ),
    )
    .orderBy(asc(rfpRequests.requestId));

  const requests: RfpRequestItem[] = rows.map((r) => ({
    id: r.id,
    requestId: r.requestId,
    status: r.status,
    requestText: r.requestText,
    lastUpdated: r.lastUpdated.toISOString(),
  }));
  const caseLabel = rfpMatter.caseName;

  return (
    <PortalChrome matters={allMatters} activeMatterId={active.id}>
      <div className="p-6 md:p-9">
        <Breadcrumb
          trail={[
            { label: "Dashboard", href: "/dashboard" },
            { label: "Discovery", href: "/discovery" },
            { label: "Requests for Production", href: "/discovery/rfp" },
            { label: caseLabel },
          ]}
        />

        <div className="mb-7">
          <p className="font-display m-0 mb-1 text-[22px] font-medium text-stone-950">
            {caseLabel}
          </p>
          <p className="m-0 text-[13px] text-stone-600">
            Respond to each request one at a time. You can save your progress and come back later.
          </p>
        </div>

        {requests.length === 0 ? (
          <p className="text-[14px] text-stone-600">No open requests at this time.</p>
        ) : (
          <div className="space-y-3">
            {requests.map((r) => {
              const badge = statusBadge(r.status);
              const preview = (r.requestText ?? "").slice(0, 140);
              const truncated = (r.requestText ?? "").length > 140;
              return (
                <Link
                  key={r.id}
                  href={`/discovery/rfp/requests/${r.id}`}
                  className="block rounded-lg border border-stone-200 bg-white p-5 shadow-sm transition-colors hover:border-stone-400"
                >
                  <div className="flex items-start justify-between gap-4">
                    <div className="min-w-0 flex-1">
                      <p className="text-[14px] font-medium text-stone-950">{r.requestId}</p>
                      <p className="mt-1 text-[13px] text-stone-600">
                        {preview}
                        {truncated ? "…" : ""}
                      </p>
                    </div>
                    <span
                      className={`inline-flex shrink-0 items-center rounded px-2.5 py-1 text-xs font-medium ${badge.classes}`}
                    >
                      {badge.label}
                    </span>
                  </div>
                </Link>
              );
            })}
          </div>
        )}
      </div>
    </PortalChrome>
  );
}
