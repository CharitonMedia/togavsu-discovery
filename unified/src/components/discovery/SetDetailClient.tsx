"use client";

import { useState, useEffect, useCallback } from "react";
import Link from "next/link";
import { getSetTypeLabel, questionLabel } from "@/lib/discovery-set-type";
import { useFmt } from "@/lib/time-zone-context";
import OpposingAnswersView from "@/components/discovery/OpposingAnswersView";
import type { OpposingAnalysis } from "@/lib/discovery/opposing-analysis";
import QuestionReviewPanel, {
  type LibraryObjection,
  type PrivilegeClaim,
} from "@/components/discovery/QuestionReviewPanel";

interface DiscoverySetDetail {
  id: string;
  matterId: string;
  setType: string;
  sourceFilename: string;
  status: string;
  discoveryType: string | null;
  discoveryTypeOverride: string | null;
  documentTitle: string | null;
  servingParty: string | null;
  dateServed: string | null;
  responseDeadline: string | null;
  extractedDefinitions: string | null;
  extractedInstructions: string | null;
  processingError: string | null;
  analysis: AnalysisData | null;
  parsedText: string | null;
  createdAt: string;
  updatedAt: string;
  staffReviewedAt: string | null;
  staffReviewedBy: string | null;
  clientNotifiedAt: string | null;
  clientSubmittedAt: string | null;
  approvedForClientAt: string | null;
  approvedForClientBy: string | null;
  clientFormDocumentId: string | null;
  responseServedAt: string | null;
  responseServedBy: string | null;
  firmReviewDoneAt: string | null;
  firmReviewDoneBy: string | null;
  attorneyApprovedAt: string | null;
  attorneyApprovedBy: string | null;
  partyLabel: string;
}

interface Supplement {
  id: string;
  text: string;
  files: Array<{ documentId: string; fileName: string }> | null;
  createdAt: string;
  firmText: string | null;
  firmNotes: string | null;
  reviewedBy: string | null;
  reviewedAt: string | null;
}

interface AnalysisData {
  disclosures: Array<{
    question_number: string;
    summary: string;
    completeness: string;
  }>;
  objections: Array<{
    question_number: string;
    grounds: string;
    text: string;
  }>;
  flags: Array<{
    type: string;
    description: string;
    related_questions: string[];
  }>;
  overall_assessment: string;
}

interface Entity {
  id: string;
  entityName: string;
  entityType: string | null;
  context: string | null;
  firstMentionedIn: string | null;
  mentionCount: number | null;
  contactInfo: Record<string, unknown> | null;
  flags: unknown;
}

interface Question {
  id: string;
  questionNumber: string;
  originalText: string;
  simplifiedText: string | null;
  questionType: string | null;
  isObjectionable: boolean;
  objectionGrounds: string | null;
  objectionText: string | null;
  objectionNote: string | null;
  subParts: Array<{part_label: string; text: string}> | string[] | null;
  answerType: string | null;
  validationHint: string | null;
  clientAnswer: string | null;
  clientAnswerFiles: Record<string, unknown>[] | null;
  answerState: string | null;
  validationStatus: string | null;
  validationMessage: string | null;
  validationDetails: Record<string, unknown> | null;
  attorneyNotes: string | null;
  attorneyOverride: boolean;
  firmAnswer: string | null;
  firmAnswerVersion: number | null;
  comeBack: boolean;
  privilegeClaims: PrivilegeClaim[];
  sortOrder: number;
  supplements?: Supplement[];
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
  uploaded: "Uploaded",
  processing: "Processing",
  parsed: "Parsed",
  staff_review: "Staff Review",
  sent_to_client: "Sent to Client",
  in_progress: "In Progress",
  submitted: "Submitted",
  ready: "Ready",
  error: "Error",
};

const VALIDATION_COLORS: Record<string, string> = {
  pass: "bg-sage-100 text-sage-800",
  needs_attention: "bg-yellow-100 text-yellow-800",
  fail: "bg-danger-50 text-danger-700",
  unchecked: "bg-stone-100 text-stone-600",
};

type SetResult =
  | { data: { discoverySet: DiscoverySetDetail; questions?: Question[]; entities?: Entity[] } }
  | { error: string };

async function fetchSet(matterId: string, setId: string): Promise<SetResult> {
  try {
    const res = await fetch(`/api/matters/${matterId}/discovery/${setId}`);
    if (!res.ok) {
      return { error: res.status === 404 ? "Discovery set not found" : "Failed to load" };
    }
    return { data: await res.json() };
  } catch {
    return { error: "Failed to load discovery set" };
  }
}

// discovery_type values from prompts/extract-metadata.md.
const DISCOVERY_TYPE_LABELS: Record<string, string> = {
  interrogatories: "Interrogatories",
  rfp: "Requests for production",
  mixed: "Both",
};
const typeLabel = (t: string | null) => (t ? DISCOVERY_TYPE_LABELS[t] ?? t : null);

/**
 * Detected discovery type (extract-metadata) with a staff correction dropdown.
 * The correction is discovery_type_override; shown = override ?? detected, and
 * reprocessing only rewrites discovery_type, so the correction sticks.
 */
function DiscoveryTypeControl({
  set,
  matterId,
  onChange,
}: {
  set: DiscoverySetDetail;
  matterId: string;
  onChange: (override: string | null) => void;
}) {
  const [saving, setSaving] = useState(false);
  const [err, setErr] = useState<string | null>(null);
  const detected = typeLabel(set.discoveryType);

  async function save(value: string) {
    const override = value || null;
    setSaving(true);
    setErr(null);
    try {
      const res = await fetch(`/api/matters/${matterId}/discovery/${set.id}`, {
        method: "PATCH",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ setFields: { discoveryTypeOverride: override } }),
      });
      if (!res.ok) {
        const data = await res.json().catch(() => ({}));
        setErr(data.error || "Save failed");
      } else {
        onChange(override);
      }
    } catch {
      setErr("Save failed");
    }
    setSaving(false);
  }

  return (
    <span style={{ display: "inline-flex", alignItems: "center", gap: 6, fontSize: 13, color: "var(--stone-600)" }}>
      Type:
      <select
        aria-label="Discovery type"
        value={set.discoveryTypeOverride ?? ""}
        disabled={saving}
        onChange={(e) => save(e.target.value)}
        style={{ fontSize: 12, fontWeight: 600, padding: "3px 6px", borderRadius: 6, border: "1px solid var(--stone-300)", background: "white", color: "var(--stone-800)" }}
      >
        <option value="">{detected ? `${detected} (detected)` : "Not detected"}</option>
        {Object.entries(DISCOVERY_TYPE_LABELS).map(([v, l]) => (
          <option key={v} value={v}>{l}</option>
        ))}
      </select>
      {set.discoveryTypeOverride && (
        <span style={{ fontSize: 11, color: "var(--stone-500)" }}>corrected{detected ? `; detected ${detected}` : ""}</span>
      )}
      {err && <span role="alert" style={{ fontSize: 11, color: "var(--coral-700)" }}>{err}</span>}
    </span>
  );
}

export default function SetDetailClient({ matterId, setId }: { matterId: string; setId: string }) {
  const { fmtDate, fmtDateOnly } = useFmt();
  const [set, setSet] = useState<DiscoverySetDetail | null>(null);
  const [questions, setQuestions] = useState<Question[]>([]);
  const [entities, setEntities] = useState<Entity[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);

  // Collapsible sections
  const [definitionsOpen, setDefinitionsOpen] = useState(false);
  const [instructionsOpen, setInstructionsOpen] = useState(false);

  // Editing state
  const [editingSimplified, setEditingSimplified] = useState<string | null>(null);
  const [simplifiedText, setSimplifiedText] = useState("");
  const [editingNotes, setEditingNotes] = useState<string | null>(null);
  const [notesText, setNotesText] = useState("");
  const [editingHint, setEditingHint] = useState<string | null>(null);
  const [hintText, setHintText] = useState("");
  const [saving, setSaving] = useState(false);

  // Split / merge (staff_review only)
  const [splittingId, setSplittingId] = useState<string | null>(null);
  const [splitParts, setSplitParts] = useState<Array<{ originalText: string; simplifiedText: string }>>([]);
  const [opBusy, setOpBusy] = useState(false);
  const [opError, setOpError] = useState<string | null>(null);

  // Approved for client
  const [approving, setApproving] = useState(false);
  const [approveError, setApproveError] = useState<string | null>(null);

  // Mark response served (opens client supplements)
  const [markingServed, setMarkingServed] = useState(false);
  // Stage 4 review: objection library + set-level review flags
  const [objectionLibrary, setObjectionLibrary] = useState<LibraryObjection[]>([]);
  const [reviewBusy, setReviewBusy] = useState(false);
  const [reviewError, setReviewError] = useState<string | null>(null);
  const [servedError, setServedError] = useState<string | null>(null);

  // Send to client
  const [sending, setSending] = useState(false);
  const [sendResult, setSendResult] = useState<{ success: boolean; message: string } | null>(null);

  // Export modal
  const [exportModalOpen, setExportModalOpen] = useState(false);
  const [exportOpposingParty, setExportOpposingParty] = useState("");
  const [exportCaseNumber, setExportCaseNumber] = useState("");
  const [exportCounty, setExportCounty] = useState("");
  const [exporting, setExporting] = useState(false);
  const [exportError, setExportError] = useState<string | null>(null);
  const [exportSupplemental, setExportSupplemental] = useState(false);
  const [exportNeedsPosition, setExportNeedsPosition] = useState(false);
  const [exportClientPosition, setExportClientPosition] = useState("");
  const [exportResult, setExportResult] = useState<{ documentId: string; displayName: string } | null>(null);

  // Reprocess
  const [reprocessing, setReprocessing] = useState(false);

  // Same try/catch/finally as the original loader: a malformed body still ends in
  // the load error instead of an endless spinner.
  const applySet = useCallback((r: SetResult) => {
    try {
      if ("error" in r) {
        setError(r.error);
      } else {
        setSet(r.data.discoverySet);
        setQuestions(r.data.questions ?? []);
        setEntities(r.data.entities ?? []);
      }
    } catch {
      setError("Failed to load discovery set");
    } finally {
      setLoading(false);
    }
  }, []);

  const setTypeOverride = useCallback((override: string | null) => {
    setSet((prev) => (prev ? { ...prev, discoveryTypeOverride: override } : prev));
  }, []);

  const loadSet = useCallback(async () => {
    applySet(await fetchSet(matterId, setId));
  }, [matterId, setId, applySet]);

  useEffect(() => {
    fetchSet(matterId, setId).then(applySet);
  }, [matterId, setId, applySet]);

  // Poll for status updates when set is processing or parsed (both are intermediate states)
  useEffect(() => {
    if (!set || set.status !== "processing" && !(set.status === "parsed" && set.setType !== "criminal_packet")) return;

    const interval = setInterval(loadSet, 5000);
    return () => clearInterval(interval);
  }, [set, loadSet]);

  async function saveQuestionField(questionId: string, field: string, value: unknown) {
    setSaving(true);
    try {
      const res = await fetch(`/api/matters/${matterId}/discovery/${setId}`, {
        method: "PATCH",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ questionId, field, value }),
      });
      if (res.ok) {
        // Update local state
        setQuestions((prev) =>
          prev.map((q) => {
            if (q.id !== questionId) return q;
            const fieldMap: Record<string, string> = {
              simplified_text: "simplifiedText",
              attorney_notes: "attorneyNotes",
              validation_hint: "validationHint",
            };
            const key = fieldMap[field] || field;
            return { ...q, [key]: value };
          }),
        );
        setEditingSimplified(null);
        setEditingNotes(null);
        setEditingHint(null);
        const data = await res.json().catch(() => ({}));
        if (data.approvalCleared) {
          setSet((prev) => (prev ? { ...prev, approvedForClientAt: null, approvedForClientBy: null } : prev));
        }
      }
    } catch { /* ignore */ }
    setSaving(false);
  }

  async function questionOp(body: Record<string, unknown>) {
    setOpBusy(true);
    setOpError(null);
    try {
      const res = await fetch(`/api/matters/${matterId}/discovery/${setId}/questions`, {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(body),
      });
      const data = await res.json().catch(() => ({}));
      if (!res.ok) {
        setOpError(data.error || "Update failed");
        return;
      }
      setSplittingId(null);
      await loadSet();
    } catch {
      setOpError("Update failed");
    } finally {
      setOpBusy(false);
    }
  }

  async function setApproval(approve: boolean) {
    setApproving(true);
    setApproveError(null);
    try {
      const res = await fetch(`/api/matters/${matterId}/discovery/${setId}/approve`, {
        method: approve ? "POST" : "DELETE",
      });
      const data = await res.json().catch(() => ({}));
      if (!res.ok) setApproveError(data.error || "Approval failed");
      else await loadSet();
    } catch {
      setApproveError("Approval failed");
    } finally {
      setApproving(false);
    }
  }

  // Library objections for the review panel's Object picker (Track A's GET /api/discovery/objections).
  const isClientSet = set?.setType === "questions_to_client";
  useEffect(() => {
    if (!isClientSet) return;
    fetch("/api/discovery/objections")
      .then((r) => (r.ok ? r.json() : []))
      .then((rows) => setObjectionLibrary(Array.isArray(rows) ? rows : []))
      .catch(() => {});
  }, [isClientSet]);

  // The review panel shows once the client has answered (or submitted).
  const inReview = (q: Question) =>
    set?.setType === "questions_to_client" && (!!set.clientSubmittedAt || !!q.clientAnswer);

  async function reviewAction(path: "review-done" | "attorney-approve", prompt: string) {
    if (!confirm(prompt)) return;
    setReviewBusy(true);
    setReviewError(null);
    try {
      const res = await fetch(`/api/matters/${matterId}/discovery/${setId}/${path}`, { method: "POST" });
      const data = await res.json().catch(() => ({}));
      if (!res.ok) setReviewError(data.error || "Failed");
      else await loadSet();
    } catch {
      setReviewError("Failed");
    } finally {
      setReviewBusy(false);
    }
  }

  async function markServed() {
    if (!confirm("Mark the response as served? The client can then send supplements to their answers.")) return;
    setMarkingServed(true);
    setServedError(null);
    try {
      const res = await fetch(`/api/matters/${matterId}/discovery/${setId}/served`, { method: "POST" });
      const data = await res.json().catch(() => ({}));
      if (!res.ok) setServedError(data.error || "Failed");
      else await loadSet();
    } catch {
      setServedError("Failed");
    } finally {
      setMarkingServed(false);
    }
  }

  async function sendToClient() {
    if (!confirm("Share these questions to the client portal? The client will receive an email notification.")) return;
    setSending(true);
    setSendResult(null);
    try {
      const res = await fetch(`/api/matters/${matterId}/discovery/${setId}/notify`, {
        method: "POST",
      });
      const data = await res.json();
      if (res.ok) {
        setSendResult({ success: true, message: `Sent to ${data.clientEmail}` });
        await loadSet();
      } else {
        setSendResult({ success: false, message: data.error || "Failed to send" });
      }
    } catch {
      setSendResult({ success: false, message: "Failed to send" });
    } finally {
      setSending(false);
    }
  }

  function openExport(supplemental: boolean) {
    setExportSupplemental(supplemental);
    setExportResult(null);
    setExportError(null);
    setExportModalOpen(true);
  }

  // Stage 5: builds the DOCX and files it on the matter; the result links to the editor.
  async function exportDocument() {
    setExporting(true);
    setExportError(null);
    try {
      if (exportNeedsPosition) {
        if (!exportClientPosition) {
          setExportError("Choose the client's position first.");
          return;
        }
        // Save it on the matter so later exports (and the caption) use it; if that
        // fails the export still passes it for this document.
        await fetch(`/api/matters/${matterId}/field`, {
          method: "PATCH",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({ key: "client_position", value: exportClientPosition }),
        }).catch(() => null);
      }
      const res = await fetch(
        `/api/matters/${matterId}/discovery/${setId}/export${exportSupplemental ? "?supplemental=1" : ""}`,
        {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({
            clientPosition: exportClientPosition || null,
            opposingParty: exportOpposingParty || null,
            caseNumber: exportCaseNumber || null,
            county: exportCounty || null,
          }),
        },
      );
      const data = await res.json().catch(() => ({}));
      if (!res.ok) {
        if (data.error === "client_position_required") setExportNeedsPosition(true);
        setExportError(data.message || data.error || "Export failed");
        return;
      }
      setExportResult({ documentId: data.documentId, displayName: data.displayName });
    } catch {
      setExportError("Export failed");
    } finally {
      setExporting(false);
    }
  }

  async function reprocess() {
    setReprocessing(true);
    try {
      const res = await fetch(`/api/matters/${matterId}/discovery/${setId}/process`, {
        method: "POST",
      });
      if (res.ok) {
        await loadSet();
      } else {
        const data = await res.json();
        setError(data.error || "Reprocessing failed");
      }
    } catch {
      setError("Reprocessing failed");
    } finally {
      setReprocessing(false);
    }
  }

  if (loading) {
    return (
      <div className="flex items-center justify-center py-20">
        <div className="animate-spin rounded-full h-8 w-8 border-2 border-copper-400 border-t-transparent" />
      </div>
    );
  }

  if (error || !set) {
    return (
      <div className="rounded-xl border border-danger-600/20 bg-danger-50 p-6 text-center">
        <p className="text-danger-700">{error || "Not found"}</p>
        <Link href={`/matters/${matterId}/discovery`} className="mt-3 inline-block text-sm text-copper-600 hover:text-copper-800">
          Back to Discovery
        </Link>
      </div>
    );
  }

  const answeredCount = questions.filter((q) => q.answerState === "answered" || q.clientAnswer).length;
  const objectionableCount = questions.filter((q) => q.isObjectionable).length;
  const totalQuestions = questions.length;

  const analysis = set.analysis as AnalysisData | null;
  const isOpposingAnswers = set.setType === "opposing_answers";
  const isCriminalPacket = set.setType === "criminal_packet";

  // --- Opposing Answers: Processing State ---
  if (isOpposingAnswers && !analysis) {
    return (
      <div className="max-w-7xl">
        <div className="mb-4">
          <Link href={`/matters/${matterId}/discovery`} className="text-sm text-stone-500 hover:text-copper-600 transition-colors">
            &larr; Back to Discovery
          </Link>
        </div>
        <div className="rounded-xl border border-stone-200 bg-white shadow-sm p-5">
          <h1 className="font-display text-xl text-stone-950">
            {set.documentTitle || set.sourceFilename}
          </h1>
          <div className="mt-2 flex items-center gap-2 text-sm">
            <span className={`inline-flex items-center rounded-full px-2.5 py-0.5 text-xs font-medium ${STATUS_COLORS[set.status] || "bg-stone-100 text-stone-700"}`}>
              {STATUS_LABELS[set.status] || set.status}
            </span>
            <DiscoveryTypeControl set={set} matterId={matterId} onChange={setTypeOverride} />
          </div>
        </div>
        {set.status === "processing" || set.status === "parsed" ? (
          <div className="mt-6 rounded-xl border border-yellow-200 bg-yellow-50/50 p-8 text-center">
            <div className="animate-spin rounded-full h-8 w-8 border-2 border-copper-400 border-t-transparent mx-auto mb-4" />
            <p className="text-sm font-medium text-stone-800">{set.status === "parsed" ? "Analyzing opposing party answers..." : "Reading document..."}</p>
            <p className="text-xs text-stone-500 mt-1">This typically takes 30-60 seconds. The page will update automatically.</p>
          </div>
        ) : set.status === "error" ? (
          <div className="mt-6 rounded-xl border border-danger-600/20 bg-danger-50 p-6 text-center">
            <p className="text-sm font-medium text-danger-700">Processing failed</p>
            {set.processingError && <p className="text-xs text-danger-600 mt-1">{set.processingError}</p>}
          </div>
        ) : (
          <div className="mt-6 rounded-xl border border-stone-200 bg-stone-50 p-6 text-center">
            <p className="text-sm text-stone-600">Analysis not yet available. Process the document from the discovery overview.</p>
          </div>
        )}
      </div>
    );
  }

  // --- Opposing Answers Analysis View (Stage 6: one tab per pass, OpposingAnswersView) ---
  if (isOpposingAnswers && analysis) {
    return (
      <div className="max-w-7xl">
        <div className="mb-4">
          <Link href={`/matters/${matterId}/discovery`} className="text-sm text-stone-500 hover:text-copper-600 transition-colors">
            &larr; Back to Discovery
          </Link>
        </div>
        <div className="rounded-xl border border-stone-200 bg-white shadow-sm p-5 mb-5">
          <h1 className="font-display text-xl text-stone-950">
            {set.documentTitle || set.sourceFilename}
          </h1>
          <div className="mt-2 flex items-center gap-3 flex-wrap text-sm text-stone-600">
            <span className={`inline-flex items-center rounded-full px-2.5 py-0.5 text-xs font-medium ${STATUS_COLORS[set.status] || "bg-stone-100 text-stone-700"}`}>
              {STATUS_LABELS[set.status] || set.status}
            </span>
            {set.servingParty && <span>From: <span className="font-medium text-stone-800">{set.servingParty}</span></span>}
            {set.dateServed && <span>Served: {fmtDateOnly(set.dateServed)}</span>}
            {set.responseDeadline && (
              <span className="text-copper-600 font-medium">
                Due: {fmtDateOnly(set.responseDeadline)}
              </span>
            )}
            <DiscoveryTypeControl set={set} matterId={matterId} onChange={setTypeOverride} />
          </div>
          {set.processingError && <p className="mt-2 text-xs text-danger-700">{set.processingError}</p>}
        </div>
        <OpposingAnswersView
          matterId={matterId}
          setId={setId}
          analysis={analysis as unknown as OpposingAnalysis}
          entities={entities}
          status={set.status}
          definitions={set.extractedDefinitions}
          instructions={set.extractedInstructions}
          parsedText={set.parsedText}
          onReload={loadSet}
        />
      </div>
    );
  }

  // --- Questions to Client View (original) ---
  return (
    <div className="max-w-7xl">
      {/* Breadcrumb */}
      <div className="mb-4">
        <Link href={`/matters/${matterId}/discovery`} className="text-sm text-stone-500 hover:text-copper-600 transition-colors">
          &larr; Back to Discovery
        </Link>
      </div>

      {/* Two-column layout */}
      <div className="flex gap-6 items-start">
        {/* Left column (~65%) */}
        <div className="flex-1 min-w-0 space-y-5">
          {/* Document header */}
          <div className="rounded-xl border border-stone-200 bg-white shadow-sm p-5">
            <h1 className="font-display text-xl text-stone-950">
              {set.documentTitle || set.sourceFilename}
            </h1>
            <div className="mt-2 flex items-center gap-3 flex-wrap text-sm text-stone-600">
              {set.servingParty && <span>From: <span className="font-medium text-stone-800">{set.servingParty}</span></span>}
              {set.dateServed && <span>Served: {fmtDateOnly(set.dateServed)}</span>}
              {set.responseDeadline && (
                <span className="text-copper-600 font-medium">
                  Due: {fmtDateOnly(set.responseDeadline)}
                </span>
              )}
              <DiscoveryTypeControl set={set} matterId={matterId} onChange={setTypeOverride} />
            </div>
          </div>

          {/* Instructions (collapsible) */}
          {set.extractedInstructions && (
            <div className="rounded-xl border border-stone-200 bg-white shadow-sm overflow-hidden">
              <button
                onClick={() => setInstructionsOpen(!instructionsOpen)}
                className="w-full px-5 py-3 bg-stone-50 border-b border-stone-200 flex items-center justify-between text-left"
              >
                <h2 className="font-display text-sm font-semibold text-stone-950">Instructions</h2>
                <span className="text-stone-400 text-sm">{instructionsOpen ? "▲" : "▼"}</span>
              </button>
              {instructionsOpen && (
                <div className="px-5 py-4 text-sm text-stone-700 whitespace-pre-wrap max-h-96 overflow-y-auto">
                  {set.extractedInstructions}
                </div>
              )}
            </div>
          )}

          {/* Definitions (collapsible) */}
          {set.extractedDefinitions && (
            <div className="rounded-xl border border-stone-200 bg-white shadow-sm overflow-hidden">
              <button
                onClick={() => setDefinitionsOpen(!definitionsOpen)}
                className="w-full px-5 py-3 bg-stone-50 border-b border-stone-200 flex items-center justify-between text-left"
              >
                <h2 className="font-display text-sm font-semibold text-stone-950">Definitions</h2>
                <span className="text-stone-400 text-sm">{definitionsOpen ? "▲" : "▼"}</span>
              </button>
              {definitionsOpen && (
                <div className="px-5 py-4 text-sm text-stone-700 whitespace-pre-wrap max-h-96 overflow-y-auto">
                  {set.extractedDefinitions}
                </div>
              )}
            </div>
          )}

          {/* Questions */}
          {questions.length > 0 && (
            <div className="space-y-3">
              <h2 className="font-display text-lg text-stone-950">
                Questions ({totalQuestions})
              </h2>
              {opError && (
                <div className="rounded-md bg-danger-50 border border-danger-600/20 px-3 py-2 text-sm text-danger-700">{opError}</div>
              )}
              {questions.map((q, idx) => (
                <div
                  key={q.id}
                  className={`rounded-xl border bg-white shadow-sm p-5 ${
                    q.isObjectionable ? "border-yellow-300" : "border-stone-200"
                  }`}
                >
                  {/* Question header */}
                  <div className="flex items-start justify-between gap-3">
                    <div className="flex items-center gap-2">
                      <span className="text-sm font-semibold text-copper-600">#{q.questionNumber}</span>
                      {q.questionType && (
                        <span className="text-xs text-stone-500 capitalize">{q.questionType}</span>
                      )}
                    </div>
                    <div className="flex items-center gap-2">
                      {set.status === "staff_review" && splittingId !== q.id && (
                        <>
                          <button
                            onClick={() => {
                              setSplittingId(q.id);
                              setSplitParts([
                                { originalText: q.originalText, simplifiedText: q.simplifiedText || "" },
                                { originalText: "", simplifiedText: "" },
                              ]);
                            }}
                            disabled={opBusy}
                            className="text-xs text-copper-600 hover:text-copper-800 disabled:opacity-50"
                          >
                            Split
                          </button>
                          {idx < questions.length - 1 && (
                            <button
                              onClick={() => {
                                const next = questions[idx + 1];
                                if (confirm(`Merge #${q.questionNumber} with #${next.questionNumber}? Text, hints and objection flags are combined.`)) {
                                  questionOp({ action: "merge", questionIds: [q.id, next.id] });
                                }
                              }}
                              disabled={opBusy}
                              className="text-xs text-copper-600 hover:text-copper-800 disabled:opacity-50"
                            >
                              Merge with next
                            </button>
                          )}
                        </>
                      )}
                      {q.isObjectionable && (
                        <span className="inline-flex items-center rounded-full bg-yellow-100 px-2 py-0.5 text-xs font-medium text-yellow-800">
                          Objectionable
                        </span>
                      )}
                      {q.validationStatus && (
                        <span className={`inline-flex items-center rounded-full px-2 py-0.5 text-xs font-medium ${
                          VALIDATION_COLORS[q.validationStatus] || "bg-stone-100 text-stone-700"
                        }`}>
                          {q.validationStatus === "pass" ? "Pass" : q.validationStatus === "needs_attention" ? "Needs Attention" : q.validationStatus === "fail" ? "Fail" : q.validationStatus === "unchecked" ? "Not checked" : q.validationStatus}
                        </span>
                      )}
                    </div>
                  </div>

                  {/* Split editor: staff divide the text into parts (2+) */}
                  {splittingId === q.id && (
                    <div className="mt-3 rounded-md border border-copper-300 bg-copper-50/40 p-3 space-y-3">
                      <p className="text-xs font-medium text-stone-600">
                        Split #{q.questionNumber} into parts. Each part becomes its own question ({q.questionNumber}a, {q.questionNumber}b, ...).
                      </p>
                      {splitParts.map((part, pi) => (
                        <div key={pi} className="space-y-1">
                          <div className="flex items-center justify-between">
                            <span className="text-xs font-semibold text-copper-600">Part {String.fromCharCode(97 + pi)}</span>
                            {splitParts.length > 2 && (
                              <button
                                onClick={() => setSplitParts((prev) => prev.filter((_, j) => j !== pi))}
                                className="text-xs text-stone-500 hover:text-danger-700"
                              >
                                Remove
                              </button>
                            )}
                          </div>
                          <textarea
                            value={part.originalText}
                            onChange={(e) => setSplitParts((prev) => prev.map((p2, j) => (j === pi ? { ...p2, originalText: e.target.value } : p2)))}
                            rows={3}
                            className="block w-full rounded-md border border-stone-200 px-3 py-2 text-sm shadow-sm focus:border-copper-400 focus:ring-1 focus:ring-copper-400"
                            placeholder="Original text for this part"
                          />
                          <textarea
                            value={part.simplifiedText}
                            onChange={(e) => setSplitParts((prev) => prev.map((p2, j) => (j === pi ? { ...p2, simplifiedText: e.target.value } : p2)))}
                            rows={2}
                            className="block w-full rounded-md border border-stone-200 px-3 py-2 text-sm shadow-sm focus:border-copper-400 focus:ring-1 focus:ring-copper-400"
                            placeholder="Plain-language version (optional)"
                          />
                        </div>
                      ))}
                      <div className="flex gap-2">
                        <button
                          onClick={() => setSplitParts((prev) => [...prev, { originalText: "", simplifiedText: "" }])}
                          className="rounded-md border border-stone-300 px-3 py-1 text-xs font-medium text-stone-600 hover:bg-stone-100"
                        >
                          Add part
                        </button>
                        <button
                          onClick={() => questionOp({ action: "split", questionId: q.id, parts: splitParts })}
                          disabled={opBusy || splitParts.some((p2) => !p2.originalText.trim())}
                          className="rounded-md bg-copper-600 px-3 py-1 text-xs font-medium text-white hover:bg-copper-800 disabled:opacity-50"
                        >
                          {opBusy ? "Saving..." : "Save split"}
                        </button>
                        <button
                          onClick={() => setSplittingId(null)}
                          className="rounded-md border border-stone-300 px-3 py-1 text-xs font-medium text-stone-600 hover:bg-stone-100"
                        >
                          Cancel
                        </button>
                      </div>
                    </div>
                  )}

                  {/* Original text */}
                  <div className="mt-3">
                    <p className="text-sm text-stone-800 leading-relaxed whitespace-pre-wrap">{q.originalText}</p>
                  </div>

                  {/* Sub-parts */}
                  {q.subParts && q.subParts.length > 0 && (
                    <div className="mt-3 ml-4 space-y-1">
                      <p className="text-xs font-medium text-stone-500">Sub-parts:</p>
                      {q.subParts.map((part, i) => (
                        <p key={i} className="text-sm text-stone-700 pl-2 border-l-2 border-stone-200">{typeof part === "string" ? part : `${part.part_label}. ${part.text}`}</p>
                      ))}
                    </div>
                  )}

                  {/* Simplified text (editable) */}
                  <div className="mt-3 pt-3 border-t border-stone-100">
                    <div className="flex items-center justify-between mb-1">
                      <p className="text-xs font-medium text-stone-500">Simplified for Client</p>
                      {editingSimplified !== q.id && (
                        <button
                          onClick={() => { setEditingSimplified(q.id); setSimplifiedText(q.simplifiedText || ""); }}
                          className="text-xs text-copper-600 hover:text-copper-800"
                        >
                          Edit
                        </button>
                      )}
                    </div>
                    {editingSimplified === q.id ? (
                      <div className="space-y-2">
                        <textarea
                          value={simplifiedText}
                          onChange={(e) => setSimplifiedText(e.target.value)}
                          rows={3}
                          className="block w-full rounded-md border border-stone-200 px-3 py-2 text-sm shadow-sm focus:border-copper-400 focus:ring-1 focus:ring-copper-400"
                          placeholder="Enter simplified version..."
                        />
                        <div className="flex gap-2">
                          <button
                            onClick={() => saveQuestionField(q.id, "simplified_text", simplifiedText)}
                            disabled={saving}
                            className="rounded-md bg-copper-600 px-3 py-1 text-xs font-medium text-white hover:bg-copper-800 disabled:opacity-50"
                          >
                            {saving ? "Saving..." : "Save"}
                          </button>
                          <button
                            onClick={() => setEditingSimplified(null)}
                            className="rounded-md border border-stone-300 px-3 py-1 text-xs font-medium text-stone-600 hover:bg-stone-100"
                          >
                            Cancel
                          </button>
                        </div>
                      </div>
                    ) : (
                      <p className="text-sm text-stone-600 italic whitespace-pre-wrap">
                        {q.simplifiedText || "No simplified text yet"}
                      </p>
                    )}
                  </div>

                  {/* Hint line (validation_hint): the portal shows it to the client as "Hint: ..." */}
                  <div className="mt-3 pt-3 border-t border-stone-100">
                    <div className="flex items-center justify-between mb-1">
                      <p className="text-xs font-medium text-stone-500">Hint shown to client</p>
                      {editingHint !== q.id && (
                        <button
                          onClick={() => { setEditingHint(q.id); setHintText(q.validationHint || ""); }}
                          className="text-xs text-copper-600 hover:text-copper-800"
                        >
                          {q.validationHint ? "Edit" : "Add"}
                        </button>
                      )}
                    </div>
                    {editingHint === q.id ? (
                      <div className="space-y-2">
                        <input
                          value={hintText}
                          onChange={(e) => setHintText(e.target.value)}
                          className="block w-full rounded-md border border-stone-200 px-3 py-2 text-sm shadow-sm focus:border-copper-400 focus:ring-1 focus:ring-copper-400"
                          placeholder="One line the client sees under the question (leave blank for none)"
                        />
                        <div className="flex gap-2">
                          <button
                            onClick={() => saveQuestionField(q.id, "validation_hint", hintText.trim() || null)}
                            disabled={saving}
                            className="rounded-md bg-copper-600 px-3 py-1 text-xs font-medium text-white hover:bg-copper-800 disabled:opacity-50"
                          >
                            {saving ? "Saving..." : "Save"}
                          </button>
                          <button
                            onClick={() => setEditingHint(null)}
                            className="rounded-md border border-stone-300 px-3 py-1 text-xs font-medium text-stone-600 hover:bg-stone-100"
                          >
                            Cancel
                          </button>
                        </div>
                      </div>
                    ) : q.validationHint ? (
                      <p className="text-sm text-stone-600">Hint: {q.validationHint}</p>
                    ) : (
                      <p className="text-xs text-stone-400">No hint</p>
                    )}
                  </div>

                  {/* Objection info (staff-only view); the review panel takes over once answered */}
                  {q.isObjectionable && !inReview(q) && (
                    <div className="mt-3 pt-3 border-t border-yellow-200 bg-yellow-50/50 rounded-md p-3 -mx-1">
                      <p className="text-xs font-medium text-yellow-800">Objection Details</p>
                      {q.objectionGrounds && (
                        <p className="text-sm text-yellow-700 mt-1">Grounds: {q.objectionGrounds}</p>
                      )}
                      {q.objectionText && (
                        <p className="text-sm text-stone-700 mt-1">{q.objectionText}</p>
                      )}
                      {q.objectionNote && (
                        <p className="text-sm text-stone-600 mt-1 italic">{q.objectionNote}</p>
                      )}
                    </div>
                  )}

                  {/* Client answer (if any) */}
                  {!inReview(q) && q.clientAnswer && (
                    <div className="mt-3 pt-3 border-t border-stone-100">
                      <p className="text-xs font-medium text-stone-500 mb-1">Client Answer</p>
                      <p className="text-sm text-stone-800 bg-stone-50 rounded-md p-3">{q.clientAnswer}</p>
                      {q.validationMessage && (
                        <p className="text-xs text-stone-500 mt-1">{q.validationMessage}</p>
                      )}
                    </div>
                  )}

                  {/* Client supplements (reviewed in the panel below) */}
                  {!inReview(q) && (q.supplements ?? []).length > 0 && (
                    <div className="mt-3 pt-3 border-t border-stone-100">
                      <p className="text-xs font-medium text-danger-700 mb-1">Client supplements</p>
                      {(q.supplements ?? []).map((sp) => (
                        <div key={sp.id} className="mb-2 rounded-md bg-stone-50 p-3">
                          <p className="text-xs text-stone-500 mb-1">
                            {fmtDate(sp.createdAt)}{sp.reviewedAt ? "" : " · not reviewed"}
                          </p>
                          {sp.text && <p className="text-sm text-stone-800 whitespace-pre-wrap">{sp.text}</p>}
                          {(sp.files ?? []).map((f) => (
                            <a
                              key={f.documentId}
                              href={`/api/documents/${f.documentId}/file`}
                              className="block text-xs text-copper-600 hover:underline mt-1"
                            >
                              {f.fileName}
                            </a>
                          ))}
                        </div>
                      ))}
                    </div>
                  )}

                  {/* Stage 4 per-question review panel */}
                  {inReview(q) && (
                    <QuestionReviewPanel
                      matterId={matterId}
                      setId={setId}
                      q={q}
                      partyLabel={set.partyLabel}
                      objections={objectionLibrary}
                      fmtDate={fmtDate}
                      onChanged={loadSet}
                    />
                  )}

                  {/* Attorney notes (collapsible, editable); in the panel once answered */}
                  {!inReview(q) && (
                  <div className="mt-3 pt-3 border-t border-stone-100">
                    <div className="flex items-center justify-between mb-1">
                      <p className="text-xs font-medium text-stone-500">Attorney Notes</p>
                      {editingNotes !== q.id && (
                        <button
                          onClick={() => { setEditingNotes(q.id); setNotesText(q.attorneyNotes || ""); }}
                          className="text-xs text-copper-600 hover:text-copper-800"
                        >
                          {q.attorneyNotes ? "Edit" : "Add"}
                        </button>
                      )}
                    </div>
                    {editingNotes === q.id ? (
                      <div className="space-y-2">
                        <textarea
                          value={notesText}
                          onChange={(e) => setNotesText(e.target.value)}
                          rows={2}
                          className="block w-full rounded-md border border-stone-200 px-3 py-2 text-sm shadow-sm focus:border-copper-400 focus:ring-1 focus:ring-copper-400"
                          placeholder="Internal notes..."
                        />
                        <div className="flex gap-2">
                          <button
                            onClick={() => saveQuestionField(q.id, "attorney_notes", notesText)}
                            disabled={saving}
                            className="rounded-md bg-copper-600 px-3 py-1 text-xs font-medium text-white hover:bg-copper-800 disabled:opacity-50"
                          >
                            {saving ? "Saving..." : "Save"}
                          </button>
                          <button
                            onClick={() => setEditingNotes(null)}
                            className="rounded-md border border-stone-300 px-3 py-1 text-xs font-medium text-stone-600 hover:bg-stone-100"
                          >
                            Cancel
                          </button>
                        </div>
                      </div>
                    ) : q.attorneyNotes ? (
                      <p className="text-sm text-stone-600 italic">{q.attorneyNotes}</p>
                    ) : null}
                  </div>
                  )}
                </div>
              ))}
            </div>
          )}

          {/* Processing / Error / No questions states */}
          {questions.length === 0 && set.setType === "questions_to_client" && (
            <>
              {(set.status === "processing" || (set.status === "parsed" && !isCriminalPacket)) ? (
                <div className="rounded-xl border border-yellow-200 bg-yellow-50/50 p-8 text-center">
                  <div className="animate-spin rounded-full h-8 w-8 border-2 border-copper-400 border-t-transparent mx-auto mb-4" />
                  <p className="text-sm font-medium text-stone-800">
                    {set.status === "parsed" ? "Extracting questions from document..." : "Processing document..."}
                  </p>
                  <p className="text-xs text-stone-500 mt-1">This typically takes 30-60 seconds. The page will update automatically.</p>
                </div>
              ) : set.status === "error" ? (
                <div className="rounded-xl border border-danger-600/20 bg-danger-50 p-6 text-center">
                  <p className="text-sm font-medium text-danger-700">Question extraction failed</p>
                  {set.processingError && (
                    <p className="text-xs text-danger-600 mt-2">{set.processingError}</p>
                  )}
                  <button
                    onClick={reprocess}
                    disabled={reprocessing}
                    className="mt-4 rounded-md bg-copper-600 px-4 py-2 text-sm font-medium text-white hover:bg-copper-800 disabled:opacity-50 transition-colors"
                  >
                    {reprocessing ? "Reprocessing..." : "Retry Processing"}
                  </button>
                </div>
              ) : (
                <div className="rounded-xl border border-stone-200 bg-white p-8 text-center">
                  <p className="text-stone-500 text-sm">No questions extracted from this document.</p>
                </div>
              )}
            </>
          )}
        </div>

        {/* Right column (~35%) */}
        <div className="w-80 shrink-0 space-y-4">
          {/* Status card */}
          <div className="rounded-xl border border-stone-200 bg-white shadow-sm overflow-hidden">
            <div className="px-4 py-3 bg-stone-50 border-b border-stone-200">
              <h3 className="font-display text-sm font-semibold text-stone-950">Status</h3>
            </div>
            <div className="px-4 py-3 space-y-3">
              <div className="flex items-center justify-between">
                <span className="text-sm text-stone-600">Current</span>
                <span className={`inline-flex items-center rounded-full px-2.5 py-0.5 text-xs font-medium ${
                  STATUS_COLORS[set.status] || "bg-stone-100 text-stone-700"
                }`}>
                  {STATUS_LABELS[set.status] || set.status}
                </span>
              </div>

              {set.processingError && (
                <div className="rounded-md bg-danger-50 border border-danger-600/20 px-3 py-2">
                  <p className="text-xs text-danger-700">{set.processingError}</p>
                </div>
              )}

              {/* Approved for client (staff_review only); files the client form PDF */}
              {set.status === "staff_review" && (
                <div className="pt-2 border-t border-stone-100 space-y-1">
                  {set.approvedForClientAt ? (
                    <>
                      <p className="text-sm text-sage-800">
                        Approved for client {fmtDate(set.approvedForClientAt)}
                        {set.approvedForClientBy === "agent" ? " (agent)" : ""}
                      </p>
                      <button
                        onClick={() => setApproval(false)}
                        disabled={approving}
                        className="text-xs text-stone-500 hover:text-danger-700 disabled:opacity-50"
                      >
                        Withdraw approval
                      </button>
                    </>
                  ) : (
                    <>
                      <button
                        onClick={() => setApproval(true)}
                        disabled={approving || questions.length === 0}
                        className="w-full rounded-md border border-copper-400 px-4 py-2 text-sm font-medium text-copper-600 hover:bg-copper-50 disabled:opacity-50 transition-colors"
                      >
                        {approving ? "Approving..." : "Approved for client"}
                      </button>
                      <p className="text-xs text-stone-500 text-center">
                        Files the client question form PDF to this matter&apos;s documents. Any later question edit clears approval.
                      </p>
                    </>
                  )}
                  {approveError && <p className="text-xs text-danger-700">{approveError}</p>}
                </div>
              )}

              {/* Client form PDF (latest filed) */}
              {set.clientFormDocumentId && (
                <div className="text-sm">
                  <a
                    href={`/api/documents/${set.clientFormDocumentId}`}
                    target="_blank"
                    rel="noreferrer"
                    className="text-copper-600 hover:text-copper-800"
                  >
                    Client question form (PDF)
                  </a>
                  {set.status === "staff_review" && !set.approvedForClientAt && (
                    <span className="text-xs text-stone-500"> (out of date; re-approve to file a new one)</span>
                  )}
                </div>
              )}

              {/* Share to client portal (staff_review, approved only) */}
              {set.status === "staff_review" && (
                <div className="pt-2 border-t border-stone-100">
                  <button
                    onClick={sendToClient}
                    disabled={sending || !set.approvedForClientAt}
                    className="w-full rounded-md bg-copper-600 px-4 py-2 text-sm font-medium text-white hover:bg-copper-800 disabled:opacity-50 transition-colors"
                  >
                    {sending ? "Sharing..." : "Share to client portal"}
                  </button>
                  <p className="text-xs text-stone-500 text-center mt-1">
                    {set.approvedForClientAt ? "Client will be emailed a notification" : "Approve for client first"}
                  </p>
                </div>
              )}

              {/* Resend Notification (when already sent) */}
              {["sent_to_client", "in_progress"].includes(set.status) && (
                <div className="pt-2 border-t border-stone-100">
                  <button
                    onClick={sendToClient}
                    disabled={sending}
                    className="w-full rounded-md border border-copper-400 px-4 py-2 text-sm font-medium text-copper-600 hover:bg-copper-50 disabled:opacity-50 transition-colors"
                  >
                    {sending ? "Sending..." : "Resend Notification"}
                  </button>
                  <p className="text-xs text-stone-500 text-center mt-1">
                    Client will receive another email
                  </p>
                </div>
              )}

              {/* Send result */}
              {sendResult && (
                <div className={`rounded-md px-3 py-2 text-sm ${
                  sendResult.success ? "bg-sage-50 text-sage-800" : "bg-danger-50 text-danger-700"
                }`}>
                  {sendResult.message}
                </div>
              )}

              {/* Client progress (when sent_to_client or later) */}
              {["sent_to_client", "in_progress", "submitted", "ready"].includes(set.status) && totalQuestions > 0 && (
                <div className="pt-2 border-t border-stone-100">
                  <p className="text-sm text-stone-600 mb-1">Client Progress</p>
                  <div className="flex items-center gap-2">
                    <div className="flex-1 h-2 bg-stone-100 rounded-full overflow-hidden">
                      <div
                        className="h-full bg-sage-400 rounded-full transition-all"
                        style={{ width: `${totalQuestions > 0 ? (answeredCount / totalQuestions) * 100 : 0}%` }}
                      />
                    </div>
                    <span className="text-xs text-stone-600 shrink-0">{answeredCount}/{totalQuestions}</span>
                  </div>
                  {set.clientNotifiedAt && (
                    <p className="text-xs text-stone-500 mt-1">
                      Notified: {fmtDate(set.clientNotifiedAt)}
                    </p>
                  )}
                  {set.clientSubmittedAt && (
                    <p className="text-xs text-sage-600 mt-0.5">
                      Submitted: {fmtDate(set.clientSubmittedAt)}
                    </p>
                  )}
                </div>
              )}

              {/* Mark response served (after the client submits) */}
              {set.clientSubmittedAt && (
                <div className="pt-2 border-t border-stone-100">
                  {set.responseServedAt ? (
                    <p className="text-xs text-stone-600">
                      Response served: {fmtDate(set.responseServedAt)}. Client can supplement answers.
                    </p>
                  ) : (
                    <>
                      <button
                        onClick={markServed}
                        disabled={markingServed}
                        className="w-full rounded-md border border-stone-300 px-4 py-2 text-sm font-medium text-stone-700 hover:bg-stone-50 disabled:opacity-50 transition-colors"
                      >
                        {markingServed ? "Saving..." : "Mark response served"}
                      </button>
                      <p className="text-xs text-stone-500 text-center mt-1">Opens supplements in the client portal</p>
                    </>
                  )}
                  {servedError && <p className="text-xs text-danger-700 mt-1">{servedError}</p>}
                </div>
              )}

              {/* Stage 4: Firm review done -> Attorney approved (status ready) */}
              {set.setType === "questions_to_client" && set.clientSubmittedAt && (
                <div style={{ paddingTop: 8, borderTop: "1px solid var(--stone-200)", display: "grid", gap: 6 }}>
                  {questions.some((q) => q.comeBack) && (
                    <p style={{ fontSize: 12, color: "var(--danger-700)", margin: 0 }}>
                      Come back to: {questions.filter((q) => q.comeBack).map((q) => `#${q.questionNumber}`).join(", ")}
                    </p>
                  )}
                  {set.firmReviewDoneAt ? (
                    <p style={{ fontSize: 12, color: "var(--stone-600)", margin: 0 }}>
                      Firm review done: {fmtDate(set.firmReviewDoneAt)}{set.firmReviewDoneBy === "agent" ? " (agent)" : ""}
                    </p>
                  ) : set.status === "submitted" ? (
                    <button
                      onClick={() => reviewAction("review-done", "Mark firm review done? Patrick gets an email for attorney review.")}
                      disabled={reviewBusy}
                      style={{ width: "100%", background: "var(--copper-600)", color: "#fff", border: "none", borderRadius: 6, padding: "8px 12px", fontSize: 14, fontWeight: 600, cursor: "pointer", opacity: reviewBusy ? 0.5 : 1 }}
                    >
                      Firm review done
                    </button>
                  ) : null}
                  {set.attorneyApprovedAt ? (
                    <p style={{ fontSize: 12, color: "var(--sage-800)", margin: 0 }}>
                      Attorney approved: {fmtDate(set.attorneyApprovedAt)}{set.attorneyApprovedBy === "agent" ? " (agent)" : ""}
                    </p>
                  ) : set.firmReviewDoneAt ? (
                    <button
                      onClick={() => reviewAction("attorney-approve", "Approve these answers? The set moves to Ready.")}
                      disabled={reviewBusy}
                      style={{ width: "100%", background: "var(--copper-600)", color: "#fff", border: "none", borderRadius: 6, padding: "8px 12px", fontSize: 14, fontWeight: 600, cursor: "pointer", opacity: reviewBusy ? 0.5 : 1 }}
                    >
                      Attorney approved
                    </button>
                  ) : null}
                  {reviewError && <p style={{ fontSize: 12, color: "var(--danger-700)", margin: 0 }}>{reviewError}</p>}
                </div>
              )}

              {set.staffReviewedAt && (
                <div className="pt-2 border-t border-stone-100">
                  <p className="text-xs text-stone-500">
                    Reviewed: {fmtDate(set.staffReviewedAt)}
                  </p>
                </div>
              )}
            </div>
          </div>

          {/* Objection Editor link */}
          {totalQuestions > 0 && set.setType === "questions_to_client" && (
            <div className="rounded-xl border border-stone-200 bg-white shadow-sm overflow-hidden">
              <div className="px-4 py-3 bg-stone-50 border-b border-stone-200">
                <h3 className="font-display text-sm font-semibold text-stone-950">Objections</h3>
              </div>
              <div className="px-4 py-3 space-y-3">
                <p className="text-xs text-stone-500">Object per question in the review panel once the client answers.</p>
                {objectionableCount > 0 && (
                  <div>
                    <p className="text-sm text-yellow-800">
                      <span className="font-semibold">{objectionableCount}</span> of {totalQuestions} questions flagged
                    </p>
                    <div className="mt-2 space-y-1">
                      {questions.filter((q) => q.isObjectionable).map((q) => (
                        <p key={q.id} className="text-xs text-yellow-700">
                          {questionLabel(q.questionNumber, q.questionType)}: {q.objectionGrounds || "Flagged"}
                        </p>
                      ))}
                    </div>
                  </div>
                )}
              </div>
            </div>
          )}

          {/* Objection summary (when no editor link shown) */}
          {(totalQuestions === 0 || set.setType !== "questions_to_client") && objectionableCount > 0 && (
            <div className="rounded-xl border border-yellow-200 bg-yellow-50 shadow-sm overflow-hidden">
              <div className="px-4 py-3 border-b border-yellow-200">
                <h3 className="font-display text-sm font-semibold text-yellow-800">Objections</h3>
              </div>
              <div className="px-4 py-3">
                <p className="text-sm text-yellow-800">
                  <span className="font-semibold">{objectionableCount}</span> of {totalQuestions} questions flagged as potentially objectionable
                </p>
                <div className="mt-2 space-y-1">
                  {questions.filter((q) => q.isObjectionable).map((q) => (
                    <p key={q.id} className="text-xs text-yellow-700">
                      {questionLabel(q.questionNumber, q.questionType)}: {q.objectionGrounds || "Flagged"}
                    </p>
                  ))}
                </div>
              </div>
            </div>
          )}

          {/* Export Response Document */}
          {totalQuestions > 0 && set.setType === "questions_to_client" && ["submitted", "ready", "in_progress", "sent_to_client"].includes(set.status) && (
            <div className="rounded-xl border border-stone-200 bg-white shadow-sm overflow-hidden">
              <div className="px-4 py-3 bg-stone-50 border-b border-stone-200">
                <h3 className="font-display text-sm font-semibold text-stone-950">Export</h3>
              </div>
              <div className="px-4 py-3 space-y-3">
                <button
                  onClick={() => openExport(false)}
                  className="block w-full rounded-md bg-stone-800 px-4 py-2 text-sm font-medium text-white text-center hover:bg-stone-900 transition-colors"
                >
                  Export Response Document
                </button>
                {questions.some((q) => (q.supplements ?? []).length > 0) && (
                  <button
                    onClick={() => openExport(true)}
                    className="block w-full rounded-md border border-stone-300 px-4 py-2 text-sm font-medium text-stone-800 text-center hover:bg-stone-100 transition-colors"
                  >
                    Export Supplemental Answers
                  </button>
                )}
                <p className="text-xs text-stone-500">
                  Files a Word document (caption, objections, answers, privilege log) in the matter&apos;s documents. Open it in the editor, then use Make final PDF.
                </p>
              </div>
            </div>
          )}

          {/* Set metadata */}
          <div className="rounded-xl border border-stone-200 bg-white shadow-sm overflow-hidden">
            <div className="px-4 py-3 bg-stone-50 border-b border-stone-200">
              <h3 className="font-display text-sm font-semibold text-stone-950">Details</h3>
            </div>
            <div className="px-4 py-3 space-y-2 text-sm">
              <div>
                <p className="text-xs text-stone-500">Type</p>
                <p className="text-stone-800">
                  {getSetTypeLabel(set.setType)}
                </p>
              </div>
              <div>
                <p className="text-xs text-stone-500">Source File</p>
                <p className="text-stone-800 truncate" title={set.sourceFilename}>{set.sourceFilename}</p>
              </div>
              <div>
                <p className="text-xs text-stone-500">Uploaded</p>
                <p className="text-stone-800">
                  {fmtDate(set.createdAt)}
                </p>
              </div>
              {totalQuestions > 0 && (
                <div>
                  <p className="text-xs text-stone-500">Questions</p>
                  <p className="text-stone-800">{totalQuestions}</p>
                </div>
              )}
            </div>
          </div>
        </div>
      </div>

      {/* Export Modal */}
      {exportModalOpen && (
        <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/40">
          <div className="bg-white rounded-xl shadow-lg w-full max-w-md mx-4 p-6">
            <h3 className="font-display text-lg text-stone-950 mb-4">
              {exportSupplemental ? "Export Supplemental Answers" : "Export Response Document"}
            </h3>
            {exportResult ? (
              <div className="rounded-md bg-stone-50 border border-stone-200 px-3 py-3 text-sm">
                <p className="text-stone-800 mb-2">Filed in the matter&apos;s documents: {exportResult.displayName}</p>
                <a
                  href={`/documents/${exportResult.documentId}/edit`}
                  className="inline-block rounded-md bg-copper-600 px-4 py-2 text-sm font-medium text-white hover:bg-copper-800"
                >
                  Open in editor
                </a>
              </div>
            ) : (
            <>
            <p className="text-sm text-stone-600 mb-4">
              The caption comes from the matter. Fill these in only to override it for this document.
            </p>
            <div className="space-y-3">
              {exportNeedsPosition && (
                <div>
                  <label className="block text-sm font-medium text-stone-700 mb-1">Client&apos;s position (saved to the matter)</label>
                  <select
                    value={exportClientPosition}
                    onChange={(e) => setExportClientPosition(e.target.value)}
                    className="block w-full rounded-md border border-stone-200 px-3 py-2 text-sm shadow-sm focus:border-copper-400 focus:ring-1 focus:ring-copper-400"
                  >
                    <option value="">Choose...</option>
                    <option value="petitioner">Petitioner</option>
                    <option value="respondent">Respondent</option>
                    <option value="plaintiff">Plaintiff</option>
                    <option value="defendant">Defendant</option>
                  </select>
                </div>
              )}
              <div>
                <label className="block text-sm font-medium text-stone-700 mb-1">Opposing Party Name</label>
                <input
                  type="text"
                  value={exportOpposingParty}
                  onChange={(e) => setExportOpposingParty(e.target.value)}
                  placeholder="e.g., Jane Doe"
                  className="block w-full rounded-md border border-stone-200 px-3 py-2 text-sm shadow-sm focus:border-copper-400 focus:ring-1 focus:ring-copper-400"
                />
              </div>
              <div>
                <label className="block text-sm font-medium text-stone-700 mb-1">Case Number</label>
                <input
                  type="text"
                  value={exportCaseNumber}
                  onChange={(e) => setExportCaseNumber(e.target.value)}
                  placeholder="e.g., 26AB-DR00123"
                  className="block w-full rounded-md border border-stone-200 px-3 py-2 text-sm shadow-sm focus:border-copper-400 focus:ring-1 focus:ring-copper-400"
                />
              </div>
              <div>
                <label className="block text-sm font-medium text-stone-700 mb-1">County</label>
                <input
                  type="text"
                  value={exportCounty}
                  onChange={(e) => setExportCounty(e.target.value)}
                  placeholder="e.g., Chariton"
                  className="block w-full rounded-md border border-stone-200 px-3 py-2 text-sm shadow-sm focus:border-copper-400 focus:ring-1 focus:ring-copper-400"
                />
              </div>
            </div>
            </>
            )}

            {exportError && (
              <div className="mt-3 rounded-md bg-danger-50 border border-danger-600/20 px-3 py-2">
                <p className="text-sm text-danger-700">{exportError}</p>
              </div>
            )}

            <div className="mt-5 flex gap-3 justify-end">
              <button
                onClick={() => { setExportModalOpen(false); setExportError(null); }}
                className="rounded-md border border-stone-300 px-4 py-2 text-sm font-medium text-stone-600 hover:bg-stone-100 transition-colors"
              >
                {exportResult ? "Close" : "Cancel"}
              </button>
              {!exportResult && (
                <button
                  onClick={exportDocument}
                  disabled={exporting}
                  className="rounded-md bg-copper-600 px-4 py-2 text-sm font-medium text-white hover:bg-copper-800 disabled:opacity-50 transition-colors"
                >
                  {exporting ? "Generating..." : "Export and file .docx"}
                </button>
              )}
            </div>
          </div>
        </div>
      )}
    </div>
  );
}
