"use client";

/**
 * Stage 4 per-question review panel (PRD-rogs-rfp-discovery.md section 7) on the
 * staff set screen, once the client has answered: answer (firm version first,
 * client's one click away), History with word diffs, uploads, notes, Come back
 * to this, Object (library picker), Claim privilege, and supplements review.
 * Replaces ObjectionsClient. Every action is an API route (docs/api/discovery.md).
 */
import { useState } from "react";
import type { CSSProperties } from "react";
import type { DiffSpan } from "@/lib/discovery/word-diff";
import { answerText } from "@/lib/discovery-set-type";

export type LibraryObjection = { key: string; label: string; text: string; active: boolean; sort: number };

export type PrivilegeClaim = {
  id: string;
  privType: string;
  basis: string;
  withheldDate: string | null;
  author: string | null;
  recipients: string | null;
  description: string;
};

export type ReviewSupplement = {
  id: string;
  text: string;
  files: Array<{ documentId: string; fileName: string }> | null;
  createdAt: string;
  firmText?: string | null;
  firmNotes?: string | null;
  reviewedBy?: string | null;
  reviewedAt: string | null;
};

export type ReviewQuestion = {
  id: string;
  questionType: string | null;
  isObjectionable: boolean;
  objectionGrounds: string | null;
  objectionText: string | null;
  clientAnswer: string | null;
  clientAnswerFiles: Record<string, unknown>[] | null;
  attorneyNotes: string | null;
  firmAnswer?: string | null;
  firmAnswerVersion?: number | null;
  comeBack?: boolean;
  privilegeClaims?: PrivilegeClaim[];
  supplements?: ReviewSupplement[];
};

type HistoryRow = {
  id: string;
  versionNumber: number;
  answerText: string | null;
  savedAt: string;
  savedBy: string;
  diff: DiffSpan[] | null;
};

const S: Record<string, CSSProperties> = {
  box: { marginTop: 12, paddingTop: 12, borderTop: "1px solid var(--stone-200)", display: "grid", gap: 12 },
  label: { fontSize: 12, fontWeight: 600, color: "var(--stone-600)", margin: "0 0 4px" },
  text: { fontSize: 14, color: "var(--stone-800)", background: "var(--stone-50)", borderRadius: 6, padding: 10, whiteSpace: "pre-wrap", margin: 0 },
  area: { width: "100%", boxSizing: "border-box", border: "1px solid var(--stone-300)", borderRadius: 6, padding: "6px 8px", fontSize: 14, fontFamily: "inherit" },
  input: { width: "100%", boxSizing: "border-box", border: "1px solid var(--stone-300)", borderRadius: 6, padding: "5px 8px", fontSize: 13 },
  btn: { background: "var(--copper-600)", color: "#fff", border: "none", borderRadius: 6, padding: "5px 12px", fontSize: 12, fontWeight: 600, cursor: "pointer" },
  btn2: { background: "#fff", color: "var(--stone-800)", border: "1px solid var(--stone-300)", borderRadius: 6, padding: "4px 10px", fontSize: 12, cursor: "pointer" },
  link: { background: "none", border: "none", padding: 0, color: "var(--copper-600)", fontSize: 12, cursor: "pointer" },
  row: { display: "flex", gap: 8, alignItems: "center", flexWrap: "wrap" },
  small: { fontSize: 12, color: "var(--stone-600)", margin: 0 },
  err: { fontSize: 12, color: "var(--danger-700)", margin: 0 },
  card: { border: "1px solid var(--stone-200)", borderRadius: 8, padding: 10, display: "grid", gap: 8 },
  ins: { background: "var(--sage-100)", color: "var(--sage-800)", textDecoration: "underline" },
  del: { background: "var(--danger-50)", color: "var(--danger-700)", textDecoration: "line-through" },
  chip: { fontSize: 11, background: "var(--copper-50)", border: "1px solid var(--copper-200)", color: "var(--copper-800)", borderRadius: 10, padding: "1px 8px" },
};

/** Client copy of renderObjectionText (lib/discovery/objections.ts imports the DB). */
function renderText(text: string, party: string, noun: string) {
  return text.replaceAll("{{party}}", party).replaceAll("{{request_noun}}", noun);
}

const PRIV_TYPES = ["Attorney-client privilege", "Work product", "Spousal privilege", "Physician-patient privilege", "Other"];

export function DiffView({ spans }: { spans: DiffSpan[] }) {
  return (
    <p style={S.text}>
      {spans.map((s, i) => (
        <span key={i} style={s.op === "ins" ? S.ins : s.op === "del" ? S.del : undefined}>
          {s.text}{" "}
        </span>
      ))}
    </p>
  );
}

export default function QuestionReviewPanel({
  matterId,
  setId,
  q,
  partyLabel,
  objections,
  fmtDate,
  onChanged,
}: {
  matterId: string;
  setId: string;
  q: ReviewQuestion;
  partyLabel: string;
  objections: LibraryObjection[];
  fmtDate: (iso: string) => string;
  onChanged: () => void | Promise<void>;
}) {
  const base = `/api/matters/${matterId}/discovery/${setId}`;
  const qBase = `${base}/questions/${q.id}`;
  const noun = q.questionType === "rfp" ? "request" : "interrogatory";

  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState<string | null>(null);
  const [showClient, setShowClient] = useState(false);
  const [firmDraft, setFirmDraft] = useState<string | null>(null);
  const [history, setHistory] = useState<HistoryRow[] | null>(null);
  const [historyOpen, setHistoryOpen] = useState(false);
  const [notes, setNotes] = useState<string | null>(null);
  const [objOpen, setObjOpen] = useState(false);
  const [grounds, setGrounds] = useState<string[]>([]);
  const [objText, setObjText] = useState("");
  const [privOpen, setPrivOpen] = useState(false);
  const [priv, setPriv] = useState({ privType: PRIV_TYPES[0], basis: "", withheldDate: "", author: "", recipients: "", description: "" });

  async function call(url: string, method: string, body?: unknown): Promise<boolean> {
    setBusy(true);
    setErr(null);
    try {
      const res = await fetch(url, {
        method,
        headers: body ? { "Content-Type": "application/json" } : undefined,
        body: body ? JSON.stringify(body) : undefined,
      });
      if (!res.ok) {
        setErr((await res.json().catch(() => ({}))).error || "Save failed");
        return false;
      }
      await onChanged();
      return true;
    } catch {
      setErr("Save failed");
      return false;
    } finally {
      setBusy(false);
    }
  }
  const patchField = (field: string, value: unknown) => call(base, "PATCH", { questionId: q.id, field, value });

  async function toggleHistory() {
    if (!historyOpen && !history) {
      const res = await fetch(`${qBase}/history`);
      const data = await res.json().catch(() => ({}));
      if (!res.ok) return setErr(data.error || "History failed to load");
      setHistory(data.history ?? []);
    }
    setHistoryOpen((v) => !v);
  }

  function openObjection() {
    setGrounds((q.objectionGrounds ?? "").split(",").map((g) => g.trim()).filter(Boolean));
    setObjText(q.objectionText ?? "");
    setObjOpen(true);
  }
  function pickObjection(key: string) {
    const o = objections.find((x) => x.key === key);
    if (!o) return;
    if (!grounds.includes(key)) setGrounds([...grounds, key]);
    setObjText((t) => (t ? t + "\n\n" : "") + renderText(o.text, partyLabel, noun));
  }
  async function saveObjection(remove: boolean) {
    const ok =
      (await patchField("is_objectionable", !remove)) &&
      (await patchField("objection_grounds", remove ? null : grounds.join(",") || null)) &&
      (await patchField("objection_text", remove ? null : objText.trim() || null));
    if (ok) setObjOpen(false);
  }

  async function addClaim() {
    const ok = await call(`${qBase}/privilege`, "POST", { ...priv, withheldDate: priv.withheldDate || null });
    if (ok) {
      setPrivOpen(false);
      setPriv({ privType: PRIV_TYPES[0], basis: "", withheldDate: "", author: "", recipients: "", description: "" });
    }
  }

  const files = (q.clientAnswerFiles ?? []) as Array<{ documentId?: string; fileName?: string }>;
  const hasFirm = q.firmAnswer != null;
  const labelOf = (key: string) => objections.find((o) => o.key === key)?.label ?? key;

  return (
    <div style={S.box}>
      <div style={{ ...S.row, justifyContent: "space-between" }}>
        <p style={{ ...S.label, margin: 0, color: "var(--stone-950)" }}>Firm review</p>
        <label style={{ ...S.small, display: "flex", gap: 6, alignItems: "center", cursor: "pointer" }}>
          <input
            type="checkbox"
            checked={!!q.comeBack}
            disabled={busy}
            onChange={(e) => patchField("come_back", e.target.checked)}
          />
          Come back to this
        </label>
      </div>

      {/* Answer: latest firm version wins, client's answer one click away */}
      <div>
        <div style={{ ...S.row, justifyContent: "space-between" }}>
          <p style={S.label}>{hasFirm ? `Firm answer (version ${q.firmAnswerVersion})` : "Client's answer"}</p>
          {hasFirm && (
            <button style={S.link} onClick={() => setShowClient((v) => !v)}>
              {showClient ? "Hide client's answer" : "Show client's answer"}
            </button>
          )}
        </div>
        <p style={S.text}>{(hasFirm ? q.firmAnswer : answerText(q.clientAnswer)) || "No answer yet"}</p>
        {hasFirm && showClient && (
          <>
            <p style={{ ...S.label, marginTop: 8 }}>Client&apos;s answer</p>
            <p style={S.text}>{answerText(q.clientAnswer) || "No answer"}</p>
          </>
        )}
        <div style={{ ...S.row, marginTop: 6 }}>
          <button style={S.link} onClick={toggleHistory}>{historyOpen ? "Hide history" : "History"}</button>
          {firmDraft === null && (
            <button style={S.link} onClick={() => setFirmDraft(q.firmAnswer ?? answerText(q.clientAnswer) ?? "")}>
              {hasFirm ? "Edit firm answer" : "Write firm answer"}
            </button>
          )}
        </div>
      </div>

      {historyOpen && history && (
        <div style={{ display: "grid", gap: 8 }}>
          {history.length === 0 && <p style={S.small}>No saved versions.</p>}
          {history.map((h) => (
            <div key={h.id}>
              <p style={S.small}>
                Version {h.versionNumber} · {fmtDate(h.savedAt)} · {h.savedBy}
              </p>
              {h.diff ? <DiffView spans={h.diff} /> : <p style={S.text}>{answerText(h.answerText) || "(blank)"}</p>}
            </div>
          ))}
        </div>
      )}

      {firmDraft !== null && (
        <div style={{ display: "grid", gap: 6 }}>
          <p style={S.small}>Saves a new firm version. The client&apos;s answer and its history are never changed.</p>
          <textarea style={S.area} rows={5} value={firmDraft} onChange={(e) => setFirmDraft(e.target.value)} />
          <div style={S.row}>
            <button
              style={S.btn}
              disabled={busy || !firmDraft.trim()}
              onClick={async () => {
                if (await call(`${qBase}/firm-answer`, "POST", { text: firmDraft })) setFirmDraft(null);
              }}
            >
              Save firm version
            </button>
            <button style={S.btn2} onClick={() => setFirmDraft(null)}>Cancel</button>
          </div>
        </div>
      )}

      {/* Client uploads */}
      {files.length > 0 && (
        <div>
          <p style={S.label}>Client uploads</p>
          {files.map((f, i) => (
            <a key={f.documentId ?? i} href={`/api/documents/${f.documentId}/file`} style={{ display: "block", fontSize: 13, color: "var(--copper-600)" }}>
              {f.fileName || "file"}
            </a>
          ))}
        </div>
      )}

      {/* Notes */}
      <div>
        <p style={S.label}>Notes</p>
        {notes === null ? (
          <div style={S.row}>
            <p style={{ ...S.small, fontStyle: "italic" }}>{q.attorneyNotes || "No notes"}</p>
            <button style={S.link} onClick={() => setNotes(q.attorneyNotes ?? "")}>{q.attorneyNotes ? "Edit" : "Add"}</button>
          </div>
        ) : (
          <div style={{ display: "grid", gap: 6 }}>
            <textarea style={S.area} rows={2} value={notes} onChange={(e) => setNotes(e.target.value)} />
            <div style={S.row}>
              <button style={S.btn} disabled={busy} onClick={async () => { if (await patchField("attorney_notes", notes)) setNotes(null); }}>Save</button>
              <button style={S.btn2} onClick={() => setNotes(null)}>Cancel</button>
            </div>
          </div>
        )}
      </div>

      {/* Object */}
      <div>
        <div style={{ ...S.row, justifyContent: "space-between" }}>
          <p style={S.label}>Objection</p>
          {!objOpen && <button style={S.link} onClick={openObjection}>{q.isObjectionable ? "Edit objection" : "Object"}</button>}
        </div>
        {!objOpen && q.isObjectionable && (
          <>
            <div style={S.row}>
              {(q.objectionGrounds ?? "").split(",").filter((g) => g.trim()).map((g) => (
                <span key={g} style={S.chip}>{labelOf(g.trim())}</span>
              ))}
            </div>
            {q.objectionText && <p style={{ ...S.text, marginTop: 6 }}>{q.objectionText}</p>}
          </>
        )}
        {objOpen && (
          <div style={{ display: "grid", gap: 6 }}>
            <select style={S.input} value="" onChange={(e) => pickObjection(e.target.value)}>
              <option value="">Add an objection from the library...</option>
              {objections.map((o) => (
                <option key={o.key} value={o.key}>{o.label}</option>
              ))}
            </select>
            <div style={S.row}>
              {grounds.map((g) => (
                <span key={g} style={S.chip}>
                  {labelOf(g)}{" "}
                  <button style={{ ...S.link, fontSize: 11 }} onClick={() => setGrounds(grounds.filter((x) => x !== g))} aria-label={`Remove ${labelOf(g)}`}>x</button>
                </span>
              ))}
            </div>
            <textarea style={S.area} rows={4} value={objText} onChange={(e) => setObjText(e.target.value)} placeholder="Objection text (make it specific to this question)" />
            <div style={S.row}>
              <button style={S.btn} disabled={busy || (!grounds.length && !objText.trim())} onClick={() => saveObjection(false)}>Save objection</button>
              {q.isObjectionable && <button style={S.btn2} disabled={busy} onClick={() => saveObjection(true)}>Remove objection</button>}
              <button style={S.btn2} onClick={() => setObjOpen(false)}>Cancel</button>
            </div>
          </div>
        )}
      </div>

      {/* Claim privilege */}
      <div>
        <div style={{ ...S.row, justifyContent: "space-between" }}>
          <p style={S.label}>Privilege</p>
          {!privOpen && <button style={S.link} onClick={() => setPrivOpen(true)}>Claim privilege</button>}
        </div>
        {(q.privilegeClaims ?? []).map((c) => (
          <div key={c.id} style={{ ...S.card, marginBottom: 6 }}>
            <p style={{ ...S.small, color: "var(--stone-800)" }}>
              <strong>{c.privType}</strong>{c.withheldDate ? ` · ${c.withheldDate}` : ""}
              {c.author ? ` · Author: ${c.author}` : ""}{c.recipients ? ` · Recipients: ${c.recipients}` : ""}
            </p>
            <p style={S.small}>Basis: {c.basis}</p>
            <p style={S.small}>{c.description}</p>
            <div>
              <button
                style={S.link}
                disabled={busy}
                onClick={() => confirm("Delete this privilege claim?") && call(`${qBase}/privilege/${c.id}`, "DELETE")}
              >
                Delete
              </button>
            </div>
          </div>
        ))}
        {privOpen && (
          <div style={S.card}>
            <p style={S.small}>
              Missouri Rule 56.01(b)(6): make the claim expressly and describe the nature of what is withheld
              well enough for the other side to assess the claim, without revealing the privileged content itself.
            </p>
            <select style={S.input} value={priv.privType} onChange={(e) => setPriv({ ...priv, privType: e.target.value })}>
              {PRIV_TYPES.map((t) => <option key={t}>{t}</option>)}
            </select>
            <input style={S.input} placeholder="Basis (the rule, statute or doctrine relied on)" value={priv.basis} onChange={(e) => setPriv({ ...priv, basis: e.target.value })} />
            <div style={S.row}>
              <label style={S.small}>Date <input type="date" style={{ ...S.input, width: "auto" }} value={priv.withheldDate} onChange={(e) => setPriv({ ...priv, withheldDate: e.target.value })} /></label>
              <input style={{ ...S.input, flex: 1, width: "auto" }} placeholder="Author" value={priv.author} onChange={(e) => setPriv({ ...priv, author: e.target.value })} />
            </div>
            <input style={S.input} placeholder="Recipients" value={priv.recipients} onChange={(e) => setPriv({ ...priv, recipients: e.target.value })} />
            <textarea style={S.area} rows={3} placeholder="Description of what is withheld (nature only, not its content)" value={priv.description} onChange={(e) => setPriv({ ...priv, description: e.target.value })} />
            <div style={S.row}>
              <button style={S.btn} disabled={busy || !priv.basis.trim() || !priv.description.trim()} onClick={addClaim}>Save claim</button>
              <button style={S.btn2} onClick={() => setPrivOpen(false)}>Cancel</button>
            </div>
          </div>
        )}
      </div>

      {(q.supplements ?? []).map((sp) => (
        <SupplementReview key={sp.id} sp={sp} base={base} fmtDate={fmtDate} call={call} busy={busy} />
      ))}

      {err && <p style={S.err}>{err}</p>}
    </div>
  );
}

function SupplementReview({
  sp,
  base,
  fmtDate,
  call,
  busy,
}: {
  sp: ReviewSupplement;
  base: string;
  fmtDate: (iso: string) => string;
  call: (url: string, method: string, body?: unknown) => Promise<boolean>;
  busy: boolean;
}) {
  const [notes, setNotes] = useState(sp.firmNotes ?? "");
  const [firm, setFirm] = useState(sp.firmText ?? sp.text);
  const url = `${base}/supplements/${sp.id}`;
  return (
    <div style={{ ...S.card, borderColor: sp.reviewedAt ? "var(--stone-200)" : "var(--danger-600)" }}>
      <p style={{ ...S.label, margin: 0, color: "var(--danger-700)" }}>
        Client supplement · {fmtDate(sp.createdAt)}
        {sp.reviewedAt ? ` · reviewed ${fmtDate(sp.reviewedAt)}` : " · not reviewed"}
      </p>
      {sp.text && <p style={S.text}>{sp.text}</p>}
      {(sp.files ?? []).map((f) => (
        <a key={f.documentId} href={`/api/documents/${f.documentId}/file`} style={{ fontSize: 13, color: "var(--copper-600)" }}>{f.fileName}</a>
      ))}
      <p style={S.label}>Notes</p>
      <textarea style={S.area} rows={2} value={notes} onChange={(e) => setNotes(e.target.value)} />
      <p style={S.label}>Firm version of the supplement</p>
      <textarea style={S.area} rows={3} value={firm} onChange={(e) => setFirm(e.target.value)} />
      <div style={S.row}>
        <button style={S.btn2} disabled={busy} onClick={() => call(url, "PATCH", { firmNotes: notes, firmText: firm })}>Save</button>
        {!sp.reviewedAt && (
          <button style={S.btn} disabled={busy} onClick={() => call(url, "PATCH", { firmNotes: notes, firmText: firm, reviewed: true })}>
            Mark supplement reviewed
          </button>
        )}
      </div>
    </div>
  );
}
