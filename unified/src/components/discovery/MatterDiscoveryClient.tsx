"use client";

import { useState, useEffect, useCallback } from "react";
import { useRouter } from "next/navigation";
import Link from "next/link";
import { getSetTypeLabel, getSetTypeBadgeClass } from "@/lib/discovery-set-type";
import { useFmt } from "@/lib/time-zone-context";

interface DiscoverySet {
  id: string;
  matterId: string;
  setType: string;
  sourceFilename: string;
  status: string;
  discoveryType: string | null;
  documentTitle: string | null;
  servingParty: string | null;
  dateServed: string | null;
  responseDeadline: string | null;
  processingError: string | null;
  createdAt: string;
}

const STATUS_COLORS: Record<string, string> = {
  uploaded: "bg-stone-100 text-stone-700",
  processing: "bg-yellow-100 text-yellow-800",
  parsed: "bg-blue-100 text-blue-800",
  staff_review: "bg-copper-100 text-copper-800",
  sent_to_client: "bg-sage-100 text-sage-800",
  in_progress: "bg-sage-100 text-sage-800",
  submitted: "bg-sage-100 text-sage-800",
  ready: "bg-sage-100 text-sage-800",
  error: "bg-danger-50 text-danger-700",
};

const STATUS_LABELS: Record<string, string> = {
  uploaded: "Uploaded — Ready to Process",
  processing: "Processing...",
  parsed: "Parsed",
  staff_review: "Staff Review",
  sent_to_client: "Sent to Client",
  in_progress: "In Progress",
  submitted: "Submitted",
  ready: "Ready",
  error: "Error",
};

type SetsResult = { sets: DiscoverySet[] } | { error: string };

async function fetchSets(matterId: string): Promise<SetsResult> {
  try {
    const res = await fetch(`/api/matters/${matterId}/discovery`);
    if (!res.ok) return { error: "Failed to load discovery sets" };
    const data = await res.json();
    return { sets: data.discoverySets ?? [] };
  } catch {
    return { error: "Failed to load discovery sets" };
  }
}

export default function MatterDiscoveryClient({ matterId }: { matterId: string }) {
  const router = useRouter();
  const { fmtDate, fmtDateOnly } = useFmt();

  const [sets, setSets] = useState<DiscoverySet[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [processingId, setProcessingId] = useState<string | null>(null);

  const applySets = useCallback((r: SetsResult) => {
    if ("error" in r) setError(r.error);
    else setSets(r.sets);
    setLoading(false);
  }, []);

  const loadSets = useCallback(async () => {
    applySets(await fetchSets(matterId));
  }, [matterId, applySets]);

  useEffect(() => {
    fetchSets(matterId).then(applySets);
  }, [matterId, applySets]);

  // Poll for status updates when any set is processing
  useEffect(() => {
    const hasProcessing = sets.some((s) => s.status === "processing");
    if (!hasProcessing) return;

    const interval = setInterval(loadSets, 5000);
    return () => clearInterval(interval);
  }, [sets, loadSets]);

  async function handleProcess(e: React.MouseEvent, setId: string) {
    e.stopPropagation(); // Don't navigate to detail page
    setProcessingId(setId);

    try {
      const res = await fetch(`/api/matters/${matterId}/discovery/${setId}/process`, {
        method: "POST",
      });
      const data = await res.json();

      if (!res.ok) {
        alert(data.error || "Processing failed");
      }

      // Reload to pick up new status
      await loadSets();
    } catch {
      alert("Failed to start processing");
    } finally {
      setProcessingId(null);
    }
  }

  if (loading) {
    return (
      <div className="flex items-center justify-center py-20">
        <div className="animate-spin rounded-full h-8 w-8 border-2 border-copper-400 border-t-transparent" />
      </div>
    );
  }

  if (error) {
    return (
      <div className="rounded-xl border border-danger-600/20 bg-danger-50 p-6 text-center">
        <p className="text-danger-700">{error}</p>
        <Link href={`/matters/${matterId}`} className="mt-3 inline-block text-sm text-copper-600 hover:text-copper-800">
          Back to Matter
        </Link>
      </div>
    );
  }

  return (
    <div className="max-w-5xl">
      {/* Header */}
      <div className="flex items-center justify-between mb-6">
        <div>
          <Link href={`/matters/${matterId}`} className="text-sm text-stone-500 hover:text-copper-600 transition-colors">
            &larr; Back to Matter
          </Link>
          <h1 className="font-display text-2xl text-stone-950 mt-1">Discovery</h1>
        </div>
      </div>
      {/* Manual upload retired (PRD-rogs-rfp section 4.6); POST .../discovery/upload stays for the API. */}
      <p className="text-sm text-stone-500 mb-4">Start a set from the matter&apos;s Documents list: ROGs / RFP button on the document.</p>

      {/* Discovery sets list */}
      {sets.length === 0 ? (
        <div className="rounded-xl border border-stone-200 bg-white p-12 text-center">
          <p className="text-stone-500 text-sm">No discovery sets yet.</p>
        </div>
      ) : (
        <div className="space-y-3">
          {sets.map((set) => (
            <div
              key={set.id}
              className="rounded-xl border border-stone-200 bg-white shadow-sm hover:shadow-md hover:border-copper-200 transition-all p-4"
            >
              <div className="flex items-start justify-between gap-4">
                <button
                  onClick={() => router.push(`/matters/${matterId}/discovery/${set.id}`)}
                  className="min-w-0 flex-1 text-left"
                >
                  <p className="font-medium text-stone-950 truncate">
                    {set.documentTitle || set.sourceFilename}
                  </p>
                  <div className="flex items-center gap-2 mt-1.5 flex-wrap">
                    <span className={`inline-flex items-center rounded-full px-2 py-0.5 text-xs font-medium ${getSetTypeBadgeClass(set.setType)}`}>
                      {getSetTypeLabel(set.setType)}
                    </span>
                    <span className={`inline-flex items-center rounded-full px-2 py-0.5 text-xs font-medium ${
                      STATUS_COLORS[set.status] || "bg-stone-100 text-stone-700"
                    }`}>
                      {STATUS_LABELS[set.status] || set.status}
                    </span>
                    {set.discoveryType && (
                      <span className="text-xs text-stone-500 capitalize">{set.discoveryType}</span>
                    )}
                  </div>
                  {set.processingError && (
                    <p className="text-xs text-danger-600 mt-1 truncate">{set.processingError}</p>
                  )}
                </button>
                <div className="flex items-center gap-3 shrink-0">
                  {/* Process button — shows for uploaded and error status */}
                  {(set.status === "uploaded" || set.status === "error") && (
                    <button
                      onClick={(e) => handleProcess(e, set.id)}
                      disabled={processingId === set.id}
                      className="rounded-md bg-copper-600 px-3 py-1.5 text-xs font-medium text-white hover:bg-copper-800 disabled:opacity-50 transition-colors"
                    >
                      {processingId === set.id ? "Starting..." : set.status === "error" ? "Retry" : "Process"}
                    </button>
                  )}
                  {set.status === "processing" && (
                    <span className="inline-flex items-center gap-1.5 text-xs text-yellow-700">
                      <span className="animate-spin h-3 w-3 border border-yellow-600 border-t-transparent rounded-full" />
                      Processing...
                    </span>
                  )}
                  <div className="text-right">
                    <p className="text-xs text-stone-500">
                      {fmtDate(set.createdAt)}
                    </p>
                    {set.responseDeadline && (
                      <p className="text-xs text-copper-600 mt-0.5">
                        Due: {fmtDateOnly(set.responseDeadline)}
                      </p>
                    )}
                  </div>
                </div>
              </div>
            </div>
          ))}
        </div>
      )}

    </div>
  );
}
