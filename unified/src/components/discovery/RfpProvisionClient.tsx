"use client";

import { useEffect, useState } from "react";
import { useRouter } from "next/navigation";
import Link from "next/link";

interface MatterOption {
  id: string;
  name: string;
  internal_number: string | null;
  practice_area_slug: string | null;
  lifecycle_status: string | null;
  billing_type: string | null;
}

interface RequestRow {
  key: string;
  kind: "RFP" | "ROG";
  number: string;
  requestText: string;
}

function newRow(): RequestRow {
  return {
    key: `${Date.now()}-${Math.random().toString(36).slice(2, 8)}`,
    kind: "RFP",
    number: "",
    requestText: "",
  };
}

export default function RfpProvisionClient() {
  const router = useRouter();

  const [matters, setMatters] = useState<MatterOption[]>([]);
  const [mattersLoading, setMattersLoading] = useState(true);
  const [mattersError, setMattersError] = useState<string | null>(null);

  const [selectedMatterId, setSelectedMatterId] = useState("");
  const [clientName, setClientName] = useState("");
  const [caseName, setCaseName] = useState("");
  const [preamble, setPreamble] = useState("");
  const [rows, setRows] = useState<RequestRow[]>([newRow()]);
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    (async () => {
      try {
        const res = await fetch("/api/matters");
        const data = await res.json();
        if (!res.ok) {
          setMattersError(data.error || "Failed to load matters");
        } else {
          setMatters(Array.isArray(data) ? data : (data.matters ?? []));
        }
      } catch {
        setMattersError("Failed to load matters");
      } finally {
        setMattersLoading(false);
      }
    })();
  }, []);

  function handleMatterChange(id: string) {
    setSelectedMatterId(id);
    const m = matters.find((x) => x.id === id);
    if (m) {
      setCaseName(m.name);
    }
  }

  function updateRow(key: string, patch: Partial<RequestRow>) {
    setRows((prev) => prev.map((r) => (r.key === key ? { ...r, ...patch } : r)));
  }

  function addRow() {
    setRows((prev) => [...prev, newRow()]);
  }

  function removeRow(key: string) {
    setRows((prev) => (prev.length === 1 ? prev : prev.filter((r) => r.key !== key)));
  }

  async function handleSubmit(e: React.FormEvent) {
    e.preventDefault();
    setError(null);

    if (!selectedMatterId) {
      setError("Please select a matter");
      return;
    }
    if (!clientName.trim() || !caseName.trim()) {
      setError("Client name and case name are required");
      return;
    }
    const requests = rows
      .filter((r) => r.number.trim().length > 0)
      .map((r) => ({
        kind: r.kind,
        number: r.number.trim(),
        requestText: r.requestText.trim() || null,
      }));
    if (requests.length === 0) {
      setError("At least one request is required");
      return;
    }

    setSubmitting(true);
    try {
      const res = await fetch("/api/discovery/rfp-received/provision", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({
          matterId: selectedMatterId,
          clientName: clientName.trim(),
          caseName: caseName.trim(),
          preamble: preamble.trim() || null,
          requests,
        }),
      });
      const data = await res.json();
      if (!res.ok) {
        setError(data.error || "Provision failed");
        setSubmitting(false);
        return;
      }
      router.push(`/discovery/rfp-received/${data.rfpMatterId}`);
    } catch (err) {
      setError((err as Error).message || "Provision failed");
      setSubmitting(false);
    }
  }

  return (
    <div className="max-w-3xl">
      <div className="mb-4">
        <Link
          href="/discovery/rfp-received"
          className="text-sm text-stone-500 hover:text-copper-600"
        >
          &larr; Back to received matters
        </Link>
      </div>
      <h1 className="font-display text-2xl text-stone-950 mb-1">Provision received RFP</h1>
      <p className="text-sm text-stone-500 mb-6">
        Select the matter, paste the preamble / definitions, then paste each request.
      </p>

      <form onSubmit={handleSubmit} className="space-y-4">
        <div className="rounded-xl border border-stone-200 bg-white p-4 space-y-4">
          {/* Matter picker */}
          <div>
            <label className="block text-sm font-medium text-stone-700 mb-1">Matter</label>
            {mattersLoading ? (
              <p className="text-sm text-stone-500">Loading matters...</p>
            ) : mattersError ? (
              <p className="text-sm text-danger-700">{mattersError}</p>
            ) : (
              <select
                value={selectedMatterId}
                onChange={(e) => handleMatterChange(e.target.value)}
                required
                className="w-full rounded-lg border border-stone-300 px-3 py-2 text-sm bg-white focus:border-copper-400 focus:outline-none focus:ring-1 focus:ring-copper-400"
              >
                <option value="">— Select a matter —</option>
                {matters.map((m) => (
                  <option key={m.id} value={m.id}>
                    {m.internal_number ?? "no #"} — {m.name}
                  </option>
                ))}
              </select>
            )}
          </div>

          <div className="grid grid-cols-2 gap-4">
            <div>
              <label className="block text-sm font-medium text-stone-700 mb-1">
                Client name (Last, First)
              </label>
              <input
                type="text"
                value={clientName}
                onChange={(e) => setClientName(e.target.value)}
                className="w-full rounded-lg border border-stone-300 px-3 py-2 text-sm focus:border-copper-400 focus:outline-none focus:ring-1 focus:ring-copper-400"
                required
              />
            </div>
            <div>
              <label className="block text-sm font-medium text-stone-700 mb-1">Case name</label>
              <input
                type="text"
                value={caseName}
                onChange={(e) => setCaseName(e.target.value)}
                className="w-full rounded-lg border border-stone-300 px-3 py-2 text-sm focus:border-copper-400 focus:outline-none focus:ring-1 focus:ring-copper-400"
                required
              />
            </div>
          </div>
          <div>
            <label className="block text-sm font-medium text-stone-700 mb-1">
              Preamble / definitions (optional)
            </label>
            <textarea
              value={preamble}
              onChange={(e) => setPreamble(e.target.value)}
              rows={6}
              placeholder="Paste the opposing counsel's preamble and definitions..."
              className="w-full rounded-lg border border-stone-300 px-3 py-2 text-sm focus:border-copper-400 focus:outline-none focus:ring-1 focus:ring-copper-400"
            />
          </div>
        </div>

        <div className="rounded-xl border border-stone-200 bg-white p-4">
          <div className="flex items-center justify-between mb-3">
            <h2 className="font-display text-lg text-stone-950">Requests</h2>
            <button
              type="button"
              onClick={addRow}
              className="rounded-md border border-stone-300 px-3 py-1.5 text-sm text-stone-700 hover:border-copper-400 hover:text-copper-700"
            >
              + Add request
            </button>
          </div>
          <div className="space-y-3">
            {rows.map((r, i) => (
              <div
                key={r.key}
                className="rounded-lg border border-stone-200 p-3 bg-stone-50/50"
              >
                <div className="flex items-center justify-between mb-2">
                  <span className="text-xs uppercase tracking-wide text-stone-500">
                    Request {i + 1}
                  </span>
                  {rows.length > 1 && (
                    <button
                      type="button"
                      onClick={() => removeRow(r.key)}
                      className="text-xs text-danger-700 hover:underline"
                    >
                      Remove
                    </button>
                  )}
                </div>
                <div className="flex gap-2 mb-2">
                  <select
                    value={r.kind}
                    onChange={(e) =>
                      updateRow(r.key, { kind: e.target.value as "RFP" | "ROG" })
                    }
                    className="rounded-lg border border-stone-300 px-2 py-1.5 text-sm bg-white"
                  >
                    <option value="RFP">RFP</option>
                    <option value="ROG">ROG</option>
                  </select>
                  <input
                    type="text"
                    placeholder="Number (e.g. 1 or 1A)"
                    value={r.number}
                    onChange={(e) => updateRow(r.key, { number: e.target.value })}
                    className="flex-1 rounded-lg border border-stone-300 px-3 py-1.5 text-sm bg-white focus:border-copper-400 focus:outline-none focus:ring-1 focus:ring-copper-400"
                  />
                </div>
                <textarea
                  value={r.requestText}
                  onChange={(e) => updateRow(r.key, { requestText: e.target.value })}
                  rows={3}
                  placeholder="Paste the request text..."
                  className="w-full rounded-lg border border-stone-300 px-3 py-2 text-sm bg-white focus:border-copper-400 focus:outline-none focus:ring-1 focus:ring-copper-400"
                />
              </div>
            ))}
          </div>
        </div>

        {error && (
          <div className="rounded-md bg-danger-50 border border-danger-600/20 px-3 py-2 text-sm text-danger-700">
            {error}
          </div>
        )}

        <div className="flex justify-end">
          <button
            type="submit"
            disabled={submitting}
            className="rounded-md bg-copper-600 px-5 py-2.5 text-sm font-medium text-white hover:bg-copper-800 disabled:opacity-50 transition-colors"
          >
            {submitting ? "Provisioning..." : "Provision matter"}
          </button>
        </div>
      </form>
    </div>
  );
}
