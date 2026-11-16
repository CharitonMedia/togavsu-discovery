"use client";

import { useEffect, useState } from "react";
import Link from "next/link";

interface ReceivedMatter {
  id: string;
  caseName: string;
  clientName: string;
  provisionedAt: string;
  receivedCounts: Record<string, number>;
}

export default function RfpReceivedIndexClient() {
  const [matters, setMatters] = useState<ReceivedMatter[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    (async () => {
      try {
        const res = await fetch("/api/discovery/rfp-received/matters");
        const data = await res.json();
        if (!res.ok) {
          setError(data.error || "Failed to load matters");
        } else {
          setMatters(data.matters || []);
        }
      } catch {
        setError("Failed to load matters");
      } finally {
        setLoading(false);
      }
    })();
  }, []);

  return (
    <div className="max-w-5xl">
      <div className="mb-6 flex items-start justify-between gap-4">
        <div>
          <h1 className="font-display text-2xl text-stone-950">Received RFP / Rogs</h1>
          <p className="text-sm text-stone-500 mt-1">
            Opposing-counsel requests for production and interrogatories. Provision a matter,
            paste requests, upload productions, then trigger Tier 1.
          </p>
        </div>
        <Link
          href="/discovery/rfp-received/new"
          className="rounded-md bg-copper-600 px-5 py-2.5 text-sm font-medium text-white hover:bg-copper-800 transition-colors"
        >
          Provision new received RFP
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
      ) : matters.length === 0 ? (
        <div className="rounded-xl border border-stone-200 bg-white p-8 text-center text-sm text-stone-500">
          No received RFP matters yet.
        </div>
      ) : (
        <div className="space-y-2">
          {matters.map((m) => {
            const total = Object.values(m.receivedCounts).reduce((a, b) => a + b, 0);
            return (
              <Link
                key={m.id}
                href={`/discovery/rfp-received/${m.id}`}
                className="block rounded-lg border border-stone-200 bg-white px-4 py-3 hover:border-copper-300 hover:bg-copper-50/50 transition-colors"
              >
                <div className="flex items-start justify-between gap-4">
                  <div>
                    <p className="font-medium text-stone-900">{m.caseName}</p>
                    <p className="text-xs text-stone-500 mt-0.5">{m.clientName}</p>
                  </div>
                  <div className="text-right">
                    <p className="text-sm font-medium text-stone-900">
                      {total} request{total === 1 ? "" : "s"}
                    </p>
                    <div className="mt-0.5 flex flex-wrap justify-end gap-1 text-xs text-stone-500">
                      {Object.entries(m.receivedCounts).map(([status, count]) => (
                        <span
                          key={status}
                          className="inline-flex items-center rounded-full bg-stone-100 px-2 py-0.5"
                        >
                          {status}: {count}
                        </span>
                      ))}
                    </div>
                  </div>
                </div>
              </Link>
            );
          })}
        </div>
      )}
    </div>
  );
}
