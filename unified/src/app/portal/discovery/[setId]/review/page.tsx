import { redirect } from "next/navigation";
import { getPortalSession } from "@/lib/portal/session";
import { getActiveMatter, listClientMatters } from "@/lib/portal/matter";
import { PortalChrome } from "@/components/portal/PortalChrome";
import { Breadcrumb } from "@/components/portal/Breadcrumb";
import { DiscoveryReviewFlow } from "@/components/portal/DiscoveryReviewFlow";

export const dynamic = "force-dynamic";

export default async function DiscoveryReviewPage({
  params,
}: {
  params: Promise<{ setId: string }>;
}) {
  const session = await getPortalSession();
  if (!session) redirect("/sign-in");

  const { setId } = await params;

  const allMatters = await listClientMatters(session.contact.id);
  const active = allMatters.length > 0 ? await getActiveMatter(session.contact.id) : null;
  if (!active) redirect("/access-ended");

  return (
    <PortalChrome matters={allMatters} activeMatterId={active.id}>
      <div className="p-6 md:p-9">
        <Breadcrumb
          trail={[
            { label: "Dashboard", href: "/dashboard" },
            { label: "Discovery", href: "/discovery" },
            { label: "Questions", href: `/discovery/${setId}` },
            { label: "Review" },
          ]}
        />
        <DiscoveryReviewFlow setId={setId} />
      </div>
    </PortalChrome>
  );
}
