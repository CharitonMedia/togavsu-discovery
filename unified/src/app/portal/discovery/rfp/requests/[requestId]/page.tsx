import { redirect } from "next/navigation";
import { loadRfpRequestForClient } from "@/lib/discovery/rfp-portal-auth";
import { getPortalSession } from "@/lib/portal/session";
import { getActiveMatter, listClientMatters } from "@/lib/portal/matter";
import { PortalChrome } from "@/components/portal/PortalChrome";
import { Breadcrumb } from "@/components/portal/Breadcrumb";
import RfpRequestDetail from "@/components/portal/RfpRequestDetail";

export const dynamic = "force-dynamic";

export default async function RfpRequestDetailPage({
  params,
}: {
  params: Promise<{ requestId: string }>;
}) {
  const { requestId } = await params;

  const session = await getPortalSession();
  if (!session) redirect("/sign-in");

  const allMatters = await listClientMatters(session.contact.id);
  const active = allMatters.length > 0 ? await getActiveMatter(session.contact.id) : null;
  if (!active) redirect("/access-ended");

  // Load request metadata server-side (with ownership check) for breadcrumb
  // and back-nav; the client component fetches the full interactive state.
  const loaded = await loadRfpRequestForClient(session.contact.id, requestId);
  if (!loaded || loaded.request.track !== "rfp_served") redirect("/access-ended");

  const requestLabel = loaded.request.requestId;
  const matterId = loaded.matter.id;

  return (
    <PortalChrome matters={allMatters} activeMatterId={active.id}>
      <div className="p-6 md:p-9">
        <Breadcrumb
          trail={[
            { label: "Dashboard", href: "/dashboard" },
            { label: "Discovery", href: "/discovery" },
            { label: "Requests for Production", href: "/discovery/rfp" },
            ...(matterId ? [{ label: "Matter", href: `/discovery/rfp/${matterId}` }] : []),
            { label: requestLabel },
          ]}
        />

        <div className="mb-6">
          <p className="font-display m-0 text-[22px] font-medium text-stone-950">{requestLabel}</p>
        </div>

        {/* Interactive section handled entirely client-side */}
        <RfpRequestDetail requestId={requestId} matterId={matterId} />
      </div>
    </PortalChrome>
  );
}
