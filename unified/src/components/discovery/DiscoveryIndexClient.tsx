"use client";

import { useEffect, useState } from "react";
import Link from "next/link";
import { getSetTypeLabel, getSetTypeBadgeClass } from "@/lib/discovery-set-type";
import { useFmt } from "@/lib/time-zone-context";

interface SetRow {
  id: string;
  matterId: string;
  matterName: string;
  internalNumber: string | null;
  setType: string;
  status: string;
  sourceFilename: string;
  documentTitle: string | null;
  discoveryType: string | null;
  servingParty: string | null;
  responseDeadline: string | null;
  createdAt: string;
  updatedAt: string;
}

const STATUS_BADGE: Record<string, string> = {
  uploaded: "bg-stone-100 text-stone-700",
  processing: "bg-amber-100 text-amber-800",
  parsed: "bg-blue-100 text-blue-800",
  staff_review: "bg-copper-100 text-copper-800",
  sent_to_client: "bg-sage-50 text-sage-800",
  in_progress: "bg-blue-100 text-blue-800",
  submitted: "bg-copper-100 text-copper-800",
  ready: "bg-sage-50 text-sage-800",
  error: "bg-red-100 text-red-800",
};

export default function DiscoveryIndexClient() {
  const { fmtDate, fmtDateOnly } = useFmt();
  const [sets, setSets] = useState<SetRow[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    (async () => {
      try {
        const res = await fetch("/api/discovery");
        if (!res.ok) throw new Error(`Failed to load discovery sets (${res.status})`);
        const data = await res.json();
        setSets(data.sets ?? []);
      } catch (err) {
        setError(err instanceof Error ? err.message : "Failed to load");
      } finally {
        setLoading(false);
      }
    })();
  }, []);

  if (loading) return <p className="text-stone-400 py-8">Loading discovery sets…</p>;
  if (error) return <p className="text-red-700 py-8">{error}</p>;

  return (
    <div>
      <div style={{ display: "flex", alignItems: "baseline", justifyContent: "space-between", marginBottom: 18 }}>
        <h1 className="font-display" style={{ fontSize: 26, fontWeight: 600, color: "var(--stone-950)" }}>
          Discovery
        </h1>
        <span className="label-caps">
          {sets.length} set{sets.length === 1 ? "" : "s"}
        </span>
      </div>

      <p className="text-stone-400" style={{ fontSize: 13, marginBottom: 16 }}>
        Discovery sets are created by uploading a served document from the matter&apos;s
        Discovery tab. RFP / Rogs production tracking lives under{" "}
        <Link href="/discovery/rfp-received" className="text-copper-600 underline">
          RFP / Rogs Received
        </Link>.
      </p>

      {sets.length === 0 ? (
        <div className="bg-white border border-stone-200 rounded-lg p-10 text-center text-stone-400">
          No discovery sets yet. Open a matter and use its Discovery tab to upload a served document.
        </div>
      ) : (
        <div className="bg-white border border-stone-200 rounded-lg overflow-hidden">
          <table className="w-full text-sm">
            <thead>
              <tr className="border-b border-stone-200 text-left">
                <th className="label-caps px-4 py-3">Matter</th>
                <th className="label-caps px-4 py-3">Document</th>
                <th className="label-caps px-4 py-3">Type</th>
                <th className="label-caps px-4 py-3">Status</th>
                <th className="label-caps px-4 py-3">Deadline</th>
                <th className="label-caps px-4 py-3">Uploaded</th>
              </tr>
            </thead>
            <tbody>
              {sets.map((s) => (
                <tr key={s.id} className="border-b border-stone-100 hover:bg-stone-50">
                  <td className="px-4 py-3">
                    <Link href={`/matters/${s.matterId}/discovery/${s.id}`} className="text-copper-600 hover:underline">
                      {s.matterName}
                    </Link>
                    {s.internalNumber && (
                      <span className="text-stone-400 ml-2 text-xs">{s.internalNumber}</span>
                    )}
                  </td>
                  <td className="px-4 py-3 text-stone-800">
                    {s.documentTitle || s.sourceFilename}
                    {s.servingParty && (
                      <span className="text-stone-400 ml-2 text-xs">from {s.servingParty}</span>
                    )}
                  </td>
                  <td className="px-4 py-3">
                    <span className={`inline-block px-2 py-0.5 rounded text-xs ${getSetTypeBadgeClass(s.setType)}`}>
                      {getSetTypeLabel(s.setType)}
                    </span>
                  </td>
                  <td className="px-4 py-3">
                    <span className={`inline-block px-2 py-0.5 rounded text-xs ${STATUS_BADGE[s.status] ?? "bg-stone-100 text-stone-700"}`}>
                      {s.status.replace(/_/g, " ")}
                    </span>
                  </td>
                  <td className="px-4 py-3 text-stone-600">{s.responseDeadline ? fmtDateOnly(s.responseDeadline) : "—"}</td>
                  <td className="px-4 py-3 text-stone-600">{fmtDate(s.createdAt)}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </div>
  );
}
