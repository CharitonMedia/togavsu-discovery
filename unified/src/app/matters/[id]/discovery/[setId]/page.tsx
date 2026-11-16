import { requireStaffSession } from "@/lib/auth-guard";
import Sidebar from "@/components/Sidebar";
import ChromeBar from "@/components/ChromeBar";
import { getAlerts } from "@/app/home/queries";
import SetDetailClient from "@/components/discovery/SetDetailClient";

export default async function Page({ params }: { params: Promise<{ id: string; setId: string }> }) {
  const session = await requireStaffSession();
  const { id, setId } = await params;
  const alerts = await getAlerts();
  const notificationCount =
    alerts.overdueInvoiceCount + alerts.trustReplenishmentCount +
    alerts.conflictsPendingCount + alerts.feeAgreementsAwaitingCount;
  return (
    <div style={{ display: "grid", gridTemplateColumns: "240px 1fr", minHeight: "100vh" }}>
      <Sidebar staffName={session.staffName} staffRole={session.staffRole} />
      <div>
        <ChromeBar staffName={session.staffName} staffInitials={session.staffInitials} notificationCount={notificationCount} />
        <main style={{ padding: "24px 28px 40px", background: "var(--stone-50)" }}>
          <SetDetailClient matterId={id} setId={setId} />
        </main>
      </div>
    </div>
  );
}
