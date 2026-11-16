import { redirect } from "next/navigation";
import { getPortalSession } from "@/lib/portal/session";
import { getActiveMatter, listClientMatters } from "@/lib/portal/matter";
import { PortalChrome } from "@/components/portal/PortalChrome";
import { Breadcrumb } from "@/components/portal/Breadcrumb";
import { DiscoverySetAnswerFlow } from "@/components/portal/DiscoverySetAnswerFlow";

export const dynamic = "force-dynamic";

export default async function DiscoveryAnswerPage({
  params,
  searchParams,
}: {
  params: Promise<{ setId: string }>;
  searchParams: Promise<{ q?: string }>;
}) {
  const session = await getPortalSession();
  if (!session) redirect("/sign-in");

  const { setId } = await params;
  const { q } = await searchParams;
  const initialIndex = q && /^\d+$/.test(q) ? parseInt(q, 10) : 0;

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
            { label: "Questions" },
          ]}
        />
        <DiscoverySetAnswerFlow setId={setId} initialIndex={initialIndex} />
      </div>
    </PortalChrome>
  );
}
