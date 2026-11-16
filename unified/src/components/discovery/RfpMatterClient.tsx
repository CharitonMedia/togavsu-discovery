"use client";

import { useCallback, useEffect, useState } from "react";
import Link from "next/link";

interface Tier1JobSummary {
  id: string;
  status: string;
  triggeredAt: string;
  completedAt: string | null;
  error: string | null;
}

interface RequestRow {
  id: string;
  requestId: string;
  track: string;
  status: string;
  requestText: string | null;
  activatedAt: string;
  latestTier1Job: Tier1JobSummary | null;
}

interface MatterInfo {
  id: string;
  caseName: string;
  clientName: string;
}

interface Tier2JobSummary {
  id: string;
  status: string;
  triggeredAt: string;
  completedAt: string | null;
  error: string | null;
  resultSummary: Record<string, unknown> | null;
}

interface Tier2State {
  gateOk: boolean;
  job: Tier2JobSummary | null;
}

function tier2StatusBadgeClass(status: string): string {
  if (status === "done") return "bg-emerald-50 text-emerald-800";
  if (status === "running" || status === "queued") return "bg-copper-50 text-copper-800";
  if (status === "failed") return "bg-danger-50 text-danger-700";
  return "bg-stone-100 text-stone-700";
}

/**
 * Minimal markdown → HTML converter for the tier2-summary.md rendering case.
 * Handles only the subset our generator emits: `#`/`##`/`###` headers,
 * `-` bullet lists, `**bold**`, `_italic_`, inline code `` ` ``, blank-line
 * paragraph breaks.
 */
function renderMarkdownMinimal(md: string): string {
  const escape = (s: string) =>
    s
      .replace(/&/g, "&amp;")
      .replace(/</g, "&lt;")
      .replace(/>/g, "&gt;");

  const inline = (s: string) =>
    escape(s)
      .replace(/`([^`]+)`/g, "<code>$1</code>")
      .replace(/\*\*([^*]+)\*\*/g, "<strong>$1</strong>")
      .replace(/\b_([^_\n]+)_\b/g, "<em>$1</em>");

  const lines = md.split("\n");
  const out: string[] = [];
  let inList = false;
  const closeList = () => {
    if (inList) {
      out.push("</ul>");
      inList = false;
    }
  };

  for (const raw of lines) {
    const line = raw.trimEnd();
    if (line === "") {
      closeList();
      continue;
    }
    const h3 = line.match(/^###\s+(.+)/);
    const h2 = line.match(/^##\s+(.+)/);
    const h1 = line.match(/^#\s+(.+)/);
    const li = line.match(/^(\s*)-\s+(.+)/);
    if (h3) {
      closeList();
      out.push(`<h3>${inline(h3[1])}</h3>`);
    } else if (h2) {
      closeList();
      out.push(`<h2>${inline(h2[1])}</h2>`);
    } else if (h1) {
      closeList();
      out.push(`<h1>${inline(h1[1])}</h1>`);
    } else if (li) {
      if (!inList) {
        out.push("<ul>");
        inList = true;
      }
      out.push(`<li>${inline(li[2])}</li>`);
    } else {
      closeList();
      out.push(`<p>${inline(line)}</p>`);
    }
  }
  closeList();
  return out.join("\n");
}

async function fetchTier2State(matterId: string): Promise<Tier2State | null> {
  try {
    const res = await fetch(`/api/discovery/tier2-run?rfpMatterId=${matterId}`);
    const data = await res.json();
    if (res.ok) {
      return { gateOk: !!data.gateOk, job: data.job ?? null };
    }
  } catch {
    /* silent — UI shows stale state, user can refresh */
  }
  return null;
}

async function fetchSummary(matterId: string): Promise<string | null> {
  try {
    const res = await fetch(`/api/discovery/tier2-summary?rfpMatterId=${matterId}`);
    const data = await res.json();
    return res.ok ? data.content : null;
  } catch {
    return null;
  }
}

export default function RfpMatterClient({ matterId }: { matterId: string }) {
  const [matter, setMatter] = useState<MatterInfo | null>(null);
  const [requests, setRequests] = useState<RequestRow[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);

  const [tier2, setTier2] = useState<Tier2State | null>(null);
  const [tier2Busy, setTier2Busy] = useState(false);
  const [tier2Error, setTier2Error] = useState<string | null>(null);
  const [summaryMd, setSummaryMd] = useState<string | null>(null);
  const [summaryLoading, setSummaryLoading] = useState(false);

  const loadTier2State = useCallback(async () => {
    const next = await fetchTier2State(matterId);
    if (next) setTier2(next);
  }, [matterId]);

  useEffect(() => {
    (async () => {
      try {
        const res = await fetch(
          `/api/discovery/rfp-received/matters/${matterId}/requests`,
        );
        const data = await res.json();
        if (!res.ok) {
          setError(data.error || "Failed to load");
        } else {
          setMatter(data.matter);
          setRequests(data.requests || []);
        }
      } catch {
        setError("Failed to load");
      } finally {
        setLoading(false);
      }
    })();
    fetchTier2State(matterId).then((next) => {
      if (next) setTier2(next);
    });
  }, [matterId]);

  // A done job shows "Loading summary" from the render where the tier2 state lands;
  // the effect below fetches the summary.
  const [prevSummaryKey, setPrevSummaryKey] = useState({ tier2, matterId });
  if (prevSummaryKey.tier2 !== tier2 || prevSummaryKey.matterId !== matterId) {
    setPrevSummaryKey({ tier2, matterId });
    if (tier2?.job?.status === "done") setSummaryLoading(true);
  }

  useEffect(() => {
    if (tier2?.job?.status === "done") {
      fetchSummary(matterId).then((md) => {
        setSummaryMd(md);
        setSummaryLoading(false);
      });
    }
    // Auto-poll while a tier2 job is in flight.
    if (tier2?.job?.status === "running" || tier2?.job?.status === "queued") {
      const t = setTimeout(loadTier2State, 3000);
      return () => clearTimeout(t);
    }
    return undefined;
  }, [tier2, matterId, loadTier2State]);

  const runTier2 = async () => {
    if (!matterId) return;
    setTier2Busy(true);
    setTier2Error(null);
    try {
      const res = await fetch("/api/discovery/tier2-run", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ rfpMatterId: matterId }),
      });
      const data = await res.json();
      if (!res.ok) {
        setTier2Error(data.error || "Failed to trigger Tier 2");
      } else {
        await loadTier2State();
      }
    } catch (err) {
      setTier2Error((err as Error).message || "Network error");
    } finally {
      setTier2Busy(false);
    }
  };

  const gateOk = tier2?.gateOk ?? false;
  const jobStatus = tier2?.job?.status ?? null;
  const buttonDisabled =
    !gateOk || tier2Busy || jobStatus === "queued" || jobStatus === "running";
  const tooltip = gateOk
    ? null
    : "Tier 2 requires at least one RFP-Received request with a completed Tier 1 job on this matter.";

  return (
    <div className="max-w-5xl">
      <div className="mb-4">
        <Link
          href="/discovery/rfp-received"
          className="text-sm text-stone-500 hover:text-copper-600"
        >
          &larr; All received matters
        </Link>
      </div>

      {loading ? (
        <div className="flex items-center justify-center py-12">
          <div className="animate-spin rounded-full h-6 w-6 border-2 border-copper-400 border-t-transparent" />
        </div>
      ) : error ? (
        <div className="rounded-md bg-danger-50 border border-danger-600/20 px-3 py-2 text-sm text-danger-700">
          {error}
        </div>
      ) : matter ? (
        <>
          <div className="mb-6 flex items-start justify-between gap-4">
            <div>
              <h1 className="font-display text-2xl text-stone-950">{matter.caseName}</h1>
              <p className="text-sm text-stone-500 mt-1">{matter.clientName}</p>
            </div>

            <div
              className="flex items-center gap-3"
              title={tooltip ?? undefined}
              data-testid="tier2-button-container"
            >
              {jobStatus && (
                <span
                  className={`inline-flex items-center rounded-full px-2 py-0.5 text-xs ${tier2StatusBadgeClass(jobStatus)}`}
                  data-testid="tier2-status-badge"
                >
                  Tier 2: {jobStatus}
                </span>
              )}
              <button
                type="button"
                onClick={runTier2}
                disabled={buttonDisabled}
                data-testid="tier2-run-button"
                className="inline-flex items-center rounded-md bg-copper-600 px-3 py-1.5 text-sm font-medium text-white hover:bg-copper-700 disabled:bg-stone-300 disabled:cursor-not-allowed"
              >
                {tier2Busy ? "Triggering..." : "Run Tier 2 Analysis"}
              </button>
            </div>
          </div>

          {tier2Error && (
            <div
              className="mb-4 rounded-md bg-danger-50 border border-danger-600/20 px-3 py-2 text-sm text-danger-700"
              data-testid="tier2-error"
            >
              {tier2Error}
            </div>
          )}

          {requests.length === 0 ? (
            <div className="rounded-xl border border-stone-200 bg-white p-8 text-center text-sm text-stone-500">
              No received-track requests on this matter yet.
            </div>
          ) : (
            <div className="rounded-xl border border-stone-200 bg-white overflow-hidden">
              <table className="w-full text-sm">
                <thead className="bg-stone-50 text-stone-600 text-xs uppercase tracking-wide">
                  <tr>
                    <th className="text-left px-4 py-2 font-medium">Request</th>
                    <th className="text-left px-4 py-2 font-medium">Track</th>
                    <th className="text-left px-4 py-2 font-medium">Status</th>
                    <th className="text-left px-4 py-2 font-medium">Tier 1</th>
                    <th className="text-right px-4 py-2 font-medium" />
                  </tr>
                </thead>
                <tbody>
                  {requests.map((r) => (
                    <tr key={r.id} className="border-t border-stone-200">
                      <td className="px-4 py-3 font-medium text-stone-900">{r.requestId}</td>
                      <td className="px-4 py-3 text-stone-600">{r.track}</td>
                      <td className="px-4 py-3">
                        <span className="inline-flex items-center rounded-full bg-stone-100 px-2 py-0.5 text-xs text-stone-700">
                          {r.status}
                        </span>
                      </td>
                      <td className="px-4 py-3 text-stone-600">
                        {r.latestTier1Job ? (
                          <span
                            className="inline-flex items-center rounded-full bg-copper-50 px-2 py-0.5 text-xs text-copper-800"
                            data-testid={`tier1-status-${r.requestId}`}
                          >
                            {r.latestTier1Job.status}
                          </span>
                        ) : (
                          <span className="text-xs text-stone-400">—</span>
                        )}
                      </td>
                      <td className="px-4 py-3 text-right">
                        <Link
                          href={`/discovery/rfp-received/requests/${r.id}`}
                          className="text-sm text-copper-700 hover:underline"
                        >
                          Open
                        </Link>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}

          {jobStatus === "done" && (
            <div
              className="mt-8 rounded-xl border border-stone-200 bg-white p-6"
              data-testid="tier2-summary-card"
            >
              <div className="flex items-center justify-between mb-4">
                <h2 className="font-display text-lg text-stone-950">Tier 2 Summary</h2>
                <a
                  href={`/api/discovery/tier2-summary?rfpMatterId=${matterId}&file=flags`}
                  target="_blank"
                  rel="noopener noreferrer"
                  className="text-sm text-copper-700 hover:underline"
                  data-testid="tier2-flags-link"
                >
                  View flags and gaps →
                </a>
              </div>
              {summaryLoading ? (
                <div className="text-sm text-stone-500">Loading summary...</div>
              ) : summaryMd ? (
                <div
                  className="prose prose-sm max-w-none"
                  data-testid="tier2-summary-content"
                  dangerouslySetInnerHTML={{ __html: renderMarkdownMinimal(summaryMd) }}
                />
              ) : (
                <div className="text-sm text-stone-500">
                  Summary file not available yet. Refresh shortly.
                </div>
              )}
            </div>
          )}

          {jobStatus === "failed" && tier2?.job?.error && (
            <div
              className="mt-8 rounded-md bg-danger-50 border border-danger-600/20 px-4 py-3 text-sm text-danger-700"
              data-testid="tier2-failure"
            >
              <p className="font-medium">Tier 2 run failed.</p>
              <p className="mt-1">{tier2.job.error}</p>
            </div>
          )}
        </>
      ) : null}
    </div>
  );
}
