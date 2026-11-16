import { redirect } from "next/navigation";
import Link from "next/link";
import { getPortalSession } from "@/lib/portal/session";
import { getActiveMatter, listClientMatters } from "@/lib/portal/matter";
import { getDiscoverySummary } from "@/lib/portal/discovery-data";
import { PortalChrome } from "@/components/portal/PortalChrome";
import { Breadcrumb } from "@/components/portal/Breadcrumb";
import { DiscoverySetsClient } from "@/components/portal/DiscoverySetsClient";

export const dynamic = "force-dynamic";

export default async function DiscoveryListPage() {
  const session = await getPortalSession();
  if (!session) redirect("/sign-in");

  const allMatters = await listClientMatters(session.contact.id);
  const active = allMatters.length > 0 ? await getActiveMatter(session.contact.id) : null;
  if (!active) redirect("/access-ended");

  const summary = await getDiscoverySummary(active.id);

  return (
    <PortalChrome matters={allMatters} activeMatterId={active.id}>
      <div className="p-6 md:p-9">
        <Breadcrumb
          trail={[
            { label: "Dashboard", href: "/dashboard" },
            { label: "Discovery" },
          ]}
        />
        <div className="mb-7">
          <p className="font-display m-0 mb-1 text-[22px] font-medium text-stone-950">
            Discovery Questionnaires
          </p>
          <p className="m-0 text-[13px] text-stone-600">
            {active.name || active.internalNumber || "Matter"}
          </p>
        </div>
        <DiscoverySetsClient />

        {summary.rfpRequestCount > 0 && (
          <Link
            href="/discovery/rfp"
            className="mt-6 block rounded-lg border border-stone-200 bg-stone-50 p-5 transition-colors hover:border-stone-400"
          >
            <div className="flex items-center justify-between gap-4">
              <div>
                <p className="m-0 text-[15px] font-medium text-stone-950">
                  Requests for Production
                </p>
                <p className="m-0 mt-0.5 text-[13px] text-stone-600">
                  You have {summary.rfpRequestCount} document request
                  {summary.rfpRequestCount === 1 ? "" : "s"} awaiting your response.
                </p>
              </div>
              <span className="inline-flex shrink-0 items-center rounded bg-amber-50 px-2.5 py-1 text-xs font-medium text-amber-800">
                {summary.rfpRequestCount} pending
              </span>
            </div>
          </Link>
        )}
      </div>
    </PortalChrome>
  );
}
