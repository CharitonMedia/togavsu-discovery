"use client";

import { useCallback, useEffect, useRef, useState } from "react";
import Link from "next/link";

interface FileEntry {
  filename: string;
  size: number;
}

interface Tier1Job {
  id: string;
  status: string;
  triggeredBy: string;
  triggeredAt: string;
  completedAt: string | null;
  error: string | null;
}

interface RequestDetailState {
  request: {
    id: string;
    rfpMatterId: string;
    requestId: string;
    track: string;
    status: string;
    requestText: string | null;
    storagePath: string;
  };
  manifest: unknown;
  latestTier1Job: Tier1Job | null;
  files: {
    raw: FileEntry[];
    sorted: FileEntry[];
    processed: FileEntry[];
  };
}

function formatBytes(n: number): string {
  if (n < 1024) return `${n} B`;
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KB`;
  return `${(n / 1024 / 1024).toFixed(1)} MB`;
}

type LoadResult = { data: RequestDetailState } | { error: string };

async function fetchRequest(requestId: string): Promise<LoadResult> {
  try {
    const res = await fetch(`/api/discovery/rfp-received/requests/${requestId}`);
    const data = await res.json();
    if (!res.ok) return { error: data.error || "Failed to load" };
    return { data };
  } catch {
    return { error: "Failed to load" };
  }
}

export default function RfpRequestClient({ requestId }: { requestId: string }) {
  const [state, setState] = useState<RequestDetailState | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [uploading, setUploading] = useState(false);
  const [triggering, setTriggering] = useState(false);
  const [isDragging, setIsDragging] = useState(false);
  const fileInputRef = useRef<HTMLInputElement | null>(null);

  const applyLoad = useCallback((r: LoadResult) => {
    if ("error" in r) {
      setError(r.error);
    } else {
      setState(r.data);
      setError(null);
    }
    setLoading(false);
  }, []);

  const load = useCallback(async () => {
    applyLoad(await fetchRequest(requestId));
  }, [requestId, applyLoad]);

  useEffect(() => {
    fetchRequest(requestId).then(applyLoad);
  }, [requestId, applyLoad]);

  async function handleFiles(files: FileList | File[]) {
    const arr = Array.from(files);
    if (arr.length === 0) return;
    setUploading(true);
    setError(null);
    try {
      const fd = new FormData();
      for (const f of arr) fd.append("files", f);
      const res = await fetch(
        `/api/discovery/rfp-received/requests/${requestId}/upload`,
        { method: "POST", body: fd },
      );
      const data = await res.json();
      if (!res.ok) {
        setError(data.error || "Upload failed");
      } else {
        await load();
      }
    } catch {
      setError("Upload failed");
    } finally {
      setUploading(false);
      if (fileInputRef.current) fileInputRef.current.value = "";
    }
  }

  async function handleTrigger() {
    if (!state) return;
    const n = state.files.raw.length;
    if (!confirm(`Run AI analysis (OCR → classify → specialist agents) on ${n} file${n === 1 ? "" : "s"}?`)) {
      return;
    }
    setTriggering(true);
    setError(null);
    try {
      const res = await fetch(
        `/api/discovery/rfp-received/requests/${requestId}/trigger-tier1`,
        { method: "POST" },
      );
      const data = await res.json();
      if (!res.ok) {
        setError(data.error || "Trigger failed");
      } else {
        await load();
      }
    } catch {
      setError("Trigger failed");
    } finally {
      setTriggering(false);
    }
  }

  if (loading) {
    return (
      <div className="flex items-center justify-center py-20">
        <div className="animate-spin rounded-full h-8 w-8 border-2 border-copper-400 border-t-transparent" />
      </div>
    );
  }
  if (error && !state) {
    return (
      <div className="rounded-md bg-danger-50 border border-danger-600/20 px-3 py-2 text-sm text-danger-700">
        {error}
      </div>
    );
  }
  if (!state) return null;

  const { request, files, latestTier1Job } = state;
  const tier1Disabled =
    triggering ||
    files.raw.length === 0 ||
    (latestTier1Job &&
      (latestTier1Job.status === "queued" ||
        latestTier1Job.status === "running" ||
        latestTier1Job.status === "complete"));

  return (
    <div className="max-w-4xl">
      <div className="mb-4">
        <Link
          href={`/discovery/rfp-received/${request.rfpMatterId}`}
          className="text-sm text-stone-500 hover:text-copper-600"
        >
          &larr; Back to matter
        </Link>
      </div>

      <div className="mb-6 flex items-start justify-between gap-4">
        <div>
          <h1 className="font-display text-2xl text-stone-950">{request.requestId}</h1>
          <p className="text-sm text-stone-500 mt-1">
            {request.track} &middot; status{" "}
            <span className="inline-flex items-center rounded-full bg-stone-100 px-2 py-0.5 text-xs text-stone-700">
              {request.status}
            </span>
          </p>
        </div>
      </div>

      {request.requestText && (
        <div className="rounded-xl border border-stone-200 bg-white p-4 mb-4">
          <p className="text-xs font-medium text-stone-500 uppercase tracking-wide mb-1">
            Request text
          </p>
          <p className="text-sm text-stone-800 whitespace-pre-wrap">{request.requestText}</p>
        </div>
      )}

      {error && (
        <div className="mb-4 rounded-md bg-danger-50 border border-danger-600/20 px-3 py-2 text-sm text-danger-700">
          {error}
        </div>
      )}

      <div className="rounded-xl border border-stone-200 bg-white p-4 mb-4">
        <p className="text-xs font-medium text-stone-500 uppercase tracking-wide mb-2">
          Upload production
        </p>
        <div
          onDragOver={(e) => {
            e.preventDefault();
            setIsDragging(true);
          }}
          onDragLeave={() => setIsDragging(false)}
          onDrop={(e) => {
            e.preventDefault();
            setIsDragging(false);
            if (e.dataTransfer.files.length > 0) handleFiles(e.dataTransfer.files);
          }}
          onClick={() => fileInputRef.current?.click()}
          className={`cursor-pointer rounded-lg border-2 border-dashed px-4 py-8 text-center transition-colors ${
            isDragging
              ? "border-copper-400 bg-copper-50"
              : "border-stone-300 bg-stone-50 hover:border-copper-300"
          }`}
        >
          <p className="text-sm text-stone-600">
            {uploading ? "Uploading..." : "Drop files here or click to choose"}
          </p>
          <input
            ref={fileInputRef}
            type="file"
            multiple
            className="hidden"
            onChange={(e) => {
              if (e.target.files) handleFiles(e.target.files);
            }}
          />
        </div>
      </div>

      <div className="rounded-xl border border-stone-200 bg-white p-4 mb-4">
        <div className="flex items-center justify-between mb-2">
          <p className="text-xs font-medium text-stone-500 uppercase tracking-wide">
            Raw files ({files.raw.length})
          </p>
        </div>
        {files.raw.length === 0 ? (
          <p className="text-sm text-stone-500">No files uploaded yet.</p>
        ) : (
          <ul className="divide-y divide-stone-100">
            {files.raw.map((f) => (
              <li
                key={f.filename}
                className="py-2 flex items-center justify-between text-sm"
              >
                <span className="text-stone-800">{f.filename}</span>
                <span className="text-stone-500">{formatBytes(f.size)}</span>
              </li>
            ))}
          </ul>
        )}
      </div>

      {latestTier1Job && latestTier1Job.status === "privilege_review_pending" && (
        <div className="rounded-xl border border-amber-400 bg-amber-50 p-4 mb-4">
          <p className="text-sm font-medium text-amber-900">Privilege review required</p>
          <p className="text-xs text-amber-800 mt-1">
            Tier 1 flagged one or more files for potential privilege. Only Patrick may resolve
            (withhold or produce). Flagged files are listed in{" "}
            <code className="bg-white/50 px-1 rounded">{request.storagePath}/processed/tier1-extract.json</code>.
          </p>
        </div>
      )}
      <div className="rounded-xl border border-stone-200 bg-white p-4 mb-4">
        <div className="flex items-center justify-between">
          <div>
            <p className="text-sm font-medium text-stone-900">Tier 1 processing</p>
            {latestTier1Job ? (
              <p className="text-xs text-stone-500 mt-0.5">
                Job {latestTier1Job.id.slice(0, 8)} &middot; status{" "}
                <span className="inline-flex items-center rounded-full bg-copper-50 px-2 py-0.5 text-xs text-copper-800">
                  {latestTier1Job.status}
                </span>
                {latestTier1Job.error && (
                  <span className="ml-2 text-danger-700">{latestTier1Job.error}</span>
                )}
              </p>
            ) : (
              <p className="text-xs text-stone-500 mt-0.5">No Tier 1 run yet.</p>
            )}
          </div>
          <button
            onClick={handleTrigger}
            disabled={!!tier1Disabled}
            className="rounded-md bg-copper-600 px-4 py-2 text-sm font-medium text-white hover:bg-copper-800 disabled:opacity-50 transition-colors"
          >
            {triggering ? "Starting..." : "Run AI Analysis"}
          </button>
        </div>
      </div>

      <div className="rounded-xl border border-stone-200 bg-white p-4">
        <p className="text-xs font-medium text-stone-500 uppercase tracking-wide mb-2">
          Processed output ({files.processed.length})
        </p>
        {files.processed.length === 0 ? (
          <p className="text-sm text-stone-500">
            No processed output yet. Run AI Analysis to produce tier1-extract.json and tier1-summary.md.
          </p>
        ) : (
          <ul className="divide-y divide-stone-100">
            {files.processed.map((f) => (
              <li
                key={f.filename}
                className="py-2 flex items-center justify-between text-sm"
              >
                <span className="text-stone-800">{f.filename}</span>
                <span className="text-stone-500">{formatBytes(f.size)}</span>
              </li>
            ))}
          </ul>
        )}
      </div>
    </div>
  );
}
