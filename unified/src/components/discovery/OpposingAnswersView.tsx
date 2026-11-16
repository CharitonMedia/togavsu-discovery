"use client";

/**
 * Answers received (opposing_answers) set screen body: one tab per analysis
 * pass, plus the outgoing-document buttons (PRD-rogs-rfp-discovery section 9).
 * Candor is labeled "Internal: speculative" wherever it shows.
 */

import { useState } from "react";
import { PARTY_ROLE_OPTIONS } from "@/config/party-roles";
import {
  CANDOR_LABEL,
  PASS_NAMES,
  contactOf,
  formatAddress,
  quoteOf,
  type ContactAddress,
  type OpposingAnalysis,
  type PassName,
  type PassState,
} from "@/lib/discovery/opposing-analysis";


/** "#3" for a bare number; "Interrogatory 3" as-is. */
const qLabel = (n: unknown) => (/^\d/.test(String(n)) ? `#${n}` : String(n));

export interface OpposingEntity {
  id: string;
  entityName: string;
  entityType: string | null;
  context: string | null;
  firstMentionedIn: string | null;
  mentionCount: number | null;
  contactInfo: unknown;
  flags: unknown;
  role?: string | null;
  contactId?: string | null;
}

const TAB_LABELS: Record<PassName, string> = {
  split: "Split",
  inventory: "Inventory",
  people: "People",
  sufficiency: "Sufficiency",
  consistency: "Consistency",
  candor: `Candor (${CANDOR_LABEL})`,
};

const DOT: Record<string, string> = { done: "bg-sage-600", failed: "bg-danger-600", pending: "bg-stone-300" };
const STATE_BADGE: Record<string, string> = {
  answered: "bg-sage-50 text-sage-800",
  objected: "bg-yellow-50 text-yellow-800",
  blank: "bg-danger-50 text-danger-700",
};

const card = "rounded-xl border border-stone-200 bg-white shadow-sm";
const btn = "rounded-md bg-copper-600 px-3 py-2 text-sm font-medium text-white hover:bg-copper-800 disabled:opacity-50 transition-colors";
const btnGhost = "rounded-md border border-copper-400 px-3 py-1.5 text-xs font-medium text-copper-600 hover:bg-copper-50 disabled:opacity-50 transition-colors";
const input = "block w-full rounded-md border border-stone-200 px-2 py-1.5 text-sm";

type Result = { ok: boolean; message: string; links?: Array<{ href: string; label: string }> };

async function post(url: string, body?: unknown): Promise<{ ok: boolean; data: Record<string, unknown> }> {
  const res = await fetch(url, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: body === undefined ? undefined : JSON.stringify(body),
  });
  return { ok: res.ok, data: await res.json().catch(() => ({})) };
}

function PassNotice({ pass }: { pass: PassState | undefined }) {
  if (!pass || pass.status === "pending") return <p className="text-sm text-stone-500">Running. This tab fills in when the pass finishes.</p>;
  if (pass.status === "failed")
    return (
      <div className="rounded-md bg-danger-50 border border-danger-600/20 px-3 py-2 text-sm text-danger-700">
        This pass failed: {pass.error || "unknown error"}. The other passes are unaffected; reprocess the set to retry.
      </div>
    );
  return null;
}

function AddToContacts({ matterId, setId, entity, onDone }: { matterId: string; setId: string; entity: OpposingEntity; onDone: () => void }) {
  const c = contactOf(entity);
  const addr: ContactAddress = typeof c.address === "string" ? { line1: c.address } : (c.address ?? {});
  const parts = entity.entityName.trim().split(/\s+/);
  const [f, setF] = useState({
    firstName: parts.length > 1 ? parts.slice(0, -1).join(" ") : parts[0],
    lastName: parts.length > 1 ? parts[parts.length - 1] : "",
    email: c.email ?? "",
    phone: c.phone ?? "",
    addressLine1: addr.line1 ?? "",
    addressLine2: addr.line2 ?? "",
    city: addr.city ?? "",
    stateCode: addr.state ?? "",
    zip: addr.zip ?? "",
    role: "witness",
  });
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState<string | null>(null);
  const set = (k: keyof typeof f) => (e: { target: { value: string } }) => setF({ ...f, [k]: e.target.value });

  async function save() {
    setBusy(true);
    setErr(null);
    try {
      const { role, phone, ...rest } = f;
      const created = await post("/api/contacts", {
        kind: "person",
        ...rest,
        phones: phone ? [{ number: phone, label: "cell" }] : [],
        matterLink: { matterId, role },
      });
      if (!created.ok) throw new Error(String(created.data.error || "Could not create the contact"));
      const res = await fetch(`/api/matters/${matterId}/discovery/${setId}/entities/${entity.id}`, {
        method: "PATCH",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ contactId: created.data.contactId }),
      });
      if (!res.ok) throw new Error("Contact created, but the row could not be marked added");
      onDone();
    } catch (e) {
      setErr(e instanceof Error ? e.message : "Failed");
    } finally {
      setBusy(false);
    }
  }

  return (
    <div className="mt-2 rounded-md border border-stone-200 bg-stone-50 p-3 space-y-2">
      <div className="grid grid-cols-2 gap-2">
        <label className="text-xs text-stone-600">First name<input className={input} value={f.firstName} onChange={set("firstName")} /></label>
        <label className="text-xs text-stone-600">Last name<input className={input} value={f.lastName} onChange={set("lastName")} /></label>
        <label className="text-xs text-stone-600">Email<input className={input} value={f.email} onChange={set("email")} /></label>
        <label className="text-xs text-stone-600">Phone<input className={input} value={f.phone} onChange={set("phone")} /></label>
        <label className="text-xs text-stone-600 col-span-2">Address<input className={input} value={f.addressLine1} onChange={set("addressLine1")} /></label>
        <label className="text-xs text-stone-600">City<input className={input} value={f.city} onChange={set("city")} /></label>
        <div className="grid grid-cols-2 gap-2">
          <label className="text-xs text-stone-600">State<input className={input} value={f.stateCode} onChange={set("stateCode")} /></label>
          <label className="text-xs text-stone-600">ZIP<input className={input} value={f.zip} onChange={set("zip")} /></label>
        </div>
        <label className="text-xs text-stone-600">Role on the matter
          <select className={input} value={f.role} onChange={set("role")}>
            {PARTY_ROLE_OPTIONS.map((o) => (
              <option key={o.value} value={o.value}>{o.label}</option>
            ))}
          </select>
        </label>
      </div>
      {err && <p className="text-xs text-danger-700">{err}</p>}
      <button className={btn} disabled={busy || (!f.firstName && !f.lastName)} onClick={save}>
        {busy ? "Saving..." : "Save contact"}
      </button>
    </div>
  );
}

export default function OpposingAnswersView({
  matterId,
  setId,
  analysis,
  entities,
  status,
  definitions,
  instructions,
  parsedText,
  onReload,
}: {
  matterId: string;
  setId: string;
  analysis: OpposingAnalysis;
  entities: OpposingEntity[];
  status: string;
  definitions: string | null;
  instructions: string | null;
  parsedText: string | null;
  onReload: () => void | Promise<void>;
}) {
  const [tab, setTab] = useState<PassName>("split");
  const [busy, setBusy] = useState<string | null>(null);
  const [result, setResult] = useState<Result | null>(null);
  const [adding, setAdding] = useState<string | null>(null);
  const [fullText, setFullText] = useState(false);

  const base = `/api/matters/${matterId}/discovery/${setId}`;
  const people = entities.filter((e) => e.entityType === "person");
  const reportId = analysis.report?.documentId;
  const running = status === "processing" || status === "parsed";

  async function action(key: string, url: string, describe: (d: Record<string, unknown>) => Result) {
    setBusy(key);
    setResult(null);
    try {
      const { ok, data } = await post(url);
      setResult(ok ? describe(data) : { ok: false, message: String(data.error || "Failed") });
    } catch {
      setResult({ ok: false, message: "Failed" });
    } finally {
      setBusy(null);
    }
  }

  const items = analysis.split?.items ?? [];
  const inv = analysis.inventory?.items ?? [];
  const suff = analysis.sufficiency?.items ?? [];
  const conflicts = analysis.consistency?.items ?? [];
  const candor = analysis.candor?.items ?? [];

  return (
    <div className="space-y-5">
      {running && (
        <div className="rounded-xl border border-yellow-200 bg-yellow-50/50 px-5 py-3 text-sm text-stone-800">
          Analysis running. Each tab fills in as its pass finishes; this page refreshes on its own.
        </div>
      )}

      {/* Actions */}
      <div className={`${card} px-5 py-4`}>
        <div className="flex flex-wrap gap-3 items-center">
          <button
            className={btn}
            disabled={!!busy || running}
            onClick={() =>
              action("motion", `${base}/draft-motion`, (d) => ({
                ok: true,
                message: `Motion drafted and filed: ${d.objectionCount} objections, ${d.deficiencyCount} deficient answers. Emailed for review.`,
                links: [{ href: String(d.editUrl), label: "Open in editor" }],
              }))
            }
          >
            {busy === "motion" ? "Drafting..." : "Draft motion to compel"}
          </button>
          <button
            className={btn}
            disabled={!!busy || running}
            onClick={() =>
              action("letter", `${base}/golden-rule-letter`, (d) => ({
                ok: true,
                message: `Golden Rule letter drafted and filed: ${d.itemCount} answers listed.${d.counselOnFile ? "" : " No opposing counsel on the matter: fill in the recipient in the editor."}`,
                links: [{ href: String(d.editUrl), label: "Open in editor" }],
              }))
            }
          >
            {busy === "letter" ? "Drafting..." : "Golden Rule letter"}
          </button>
          <button
            className={btn}
            disabled={!!busy || running || people.length === 0}
            onClick={() =>
              action("people", `${base}/people-export`, (d) => ({
                ok: true,
                message: `Exported ${d.count} people (CSV and PDF), filed to the matter.`,
                links: [
                  { href: `/api/documents/${d.csvDocumentId}/file`, label: "CSV" },
                  { href: `/documents/${d.pdfDocumentId}/view`, label: "PDF" },
                ],
              }))
            }
          >
            {busy === "people" ? "Exporting..." : "Export people (CSV + PDF)"}
          </button>
          {reportId ? (
            <a href={`/documents/${reportId}/view`} className="text-sm font-medium text-copper-600 hover:text-copper-800 underline">
              Report PDF
            </a>
          ) : (
            <span className="text-sm text-stone-500">
              Report PDF: {analysis.report?.status === "failed" ? `failed (${analysis.report.error})` : "pending"}
            </span>
          )}
        </div>
        {result && (
          <div className={`mt-3 rounded-md px-3 py-2 text-sm ${result.ok ? "bg-sage-50 text-sage-800" : "bg-danger-50 text-danger-700"}`}>
            {result.message}
            {result.links?.map((l) => (
              <a key={l.href} href={l.href} className="ml-3 text-copper-600 hover:text-copper-800 underline">
                {l.label}
              </a>
            ))}
          </div>
        )}
      </div>

      {/* Tabs */}
      <div className={`${card} overflow-hidden`}>
        <div role="tablist" className="flex flex-wrap border-b border-stone-200 bg-stone-50">
          {PASS_NAMES.map((p) => (
            <button
              key={p}
              role="tab"
              aria-selected={tab === p}
              onClick={() => setTab(p)}
              className={`px-4 py-2.5 text-sm flex items-center gap-2 border-b-2 ${
                tab === p ? "border-copper-600 text-stone-950 font-medium bg-white" : "border-transparent text-stone-600 hover:text-stone-900"
              } ${p === "candor" ? "italic" : ""}`}
            >
              <span className={`h-2 w-2 rounded-full ${DOT[analysis[p]?.status ?? "pending"]}`} aria-label={analysis[p]?.status ?? "pending"} />
              {TAB_LABELS[p]}
            </button>
          ))}
        </div>

        <div role="tabpanel" className="p-5 space-y-3">
          <PassNotice pass={analysis[tab]} />

          {tab === "split" && (
            <>
              {instructions && (
                <details className="text-sm"><summary className="cursor-pointer font-medium text-stone-800">Instructions</summary><p className="mt-2 whitespace-pre-wrap text-stone-700">{instructions}</p></details>
              )}
              {definitions && (
                <details className="text-sm"><summary className="cursor-pointer font-medium text-stone-800">Definitions</summary><p className="mt-2 whitespace-pre-wrap text-stone-700">{definitions}</p></details>
              )}
              <div className="divide-y divide-stone-100">
                {items.map((i) => (
                  <div key={i.number} className="py-3 text-sm">
                    <p className="font-semibold text-copper-600">{qLabel(i.number)}</p>
                    <p className="text-stone-800 whitespace-pre-wrap">{i.question}</p>
                    {!i.combined && <p className="mt-1 text-stone-600 whitespace-pre-wrap"><span className="font-medium">Answer: </span>{i.answer || "(none)"}</p>}
                  </div>
                ))}
              </div>
              {parsedText && (
                <div>
                  <button className={btnGhost} onClick={() => setFullText(!fullText)}>{fullText ? "Hide" : "Show"} full document text</button>
                  {fullText && <div className="mt-2 text-sm text-stone-700 whitespace-pre-wrap max-h-[600px] overflow-y-auto">{parsedText}</div>}
                </div>
              )}
            </>
          )}

          {tab === "inventory" && (
            <>
              {inv.length > 0 && (
                <p className="text-sm text-stone-600">
                  {(["answered", "objected", "blank"] as const).map((s) => `${inv.filter((i) => i.state === s).length} ${s}`).join(", ")}
                </p>
              )}
              <div className="divide-y divide-stone-100">
                {inv.map((i) => (
                  <div key={i.question_number} className="py-3 text-sm">
                    <div className="flex items-center gap-2">
                      <span className="font-semibold text-copper-600">{qLabel(i.question_number)}</span>
                      <span className={`rounded-full px-2 py-0.5 text-xs font-medium ${STATE_BADGE[i.state]}`}>{i.state}</span>
                    </div>
                    {i.answer_summary && <p className="text-stone-700 mt-1">{i.answer_summary}</p>}
                    {i.objection && (
                      <p className="mt-1 text-yellow-800"><span className="font-medium">Objection ({i.objection.grounds}): </span>{i.objection.text}</p>
                    )}
                  </div>
                ))}
              </div>
            </>
          )}

          {tab === "people" && (
            <>
              <div className="flex items-center justify-between">
                <p className="text-sm text-stone-600">{people.length} people named in the answers</p>
                <button
                  className={btnGhost}
                  disabled={!!busy}
                  onClick={() => action("email", `${base}/email-entities`, (d) => ({ ok: true, message: `Sent to ${(d.sentTo as string[] | undefined)?.join(", ")}` }))}
                >
                  Email to paralegal
                </button>
              </div>
              {(analysis.people?.conflictFlags ?? []).map((f, i) => (
                <p key={i} className="rounded-md bg-danger-50 px-3 py-2 text-xs text-danger-700">{f.description}</p>
              ))}
              <div className="divide-y divide-stone-100">
                {people.map((e) => {
                  const c = contactOf(e);
                  const contact = [formatAddress(c.address), c.phone, c.email].filter(Boolean).join(" | ");
                  return (
                    <div key={e.id} className="py-3 text-sm">
                      <div className="flex items-start justify-between gap-3">
                        <div>
                          <p className="font-medium text-stone-900">
                            {e.entityName}
                            {e.role && <span className="ml-2 text-xs text-stone-500">{e.role}</span>}
                          </p>
                          {e.context && <p className="text-stone-700">{e.context}</p>}
                          {quoteOf(e) && <p className="text-stone-500 italic">{qLabel(e.firstMentionedIn)}: &ldquo;{quoteOf(e)}&rdquo;</p>}
                          {contact && <p className="text-copper-600 text-xs mt-0.5">{contact}</p>}
                        </div>
                        {e.contactId ? (
                          <span className="shrink-0 rounded-full bg-sage-50 px-2 py-0.5 text-xs font-medium text-sage-800">Added to contacts</span>
                        ) : (
                          <button className={`${btnGhost} shrink-0`} onClick={() => setAdding(adding === e.id ? null : e.id)}>
                            {adding === e.id ? "Cancel" : "Add to contacts"}
                          </button>
                        )}
                      </div>
                      {adding === e.id && !e.contactId && (
                        <AddToContacts
                          matterId={matterId}
                          setId={setId}
                          entity={e}
                          onDone={async () => {
                            setAdding(null);
                            await onReload();
                          }}
                        />
                      )}
                    </div>
                  );
                })}
              </div>
            </>
          )}

          {tab === "sufficiency" && (
            <>
              {suff.length > 0 && (
                <p className="text-sm text-stone-600">
                  {suff.filter((s) => s.meets_call).length} of {suff.length} answers meet the call of the question. Deficiencies:
                </p>
              )}
              <div className="divide-y divide-stone-100">
                {suff.filter((s) => !s.meets_call).map((s) => (
                  <div key={s.question_number} className="py-3 text-sm">
                    <div className="flex items-center gap-2">
                      <span className="font-semibold text-copper-600">{qLabel(s.question_number)}</span>
                      <span className="rounded-full bg-danger-50 px-2 py-0.5 text-xs font-medium text-danger-700">{s.completeness}</span>
                    </div>
                    {s.missing && <p className="mt-1 text-stone-800"><span className="font-medium">Missing: </span>{s.missing}</p>}
                    {s.why && <p className="text-stone-600">{s.why}</p>}
                  </div>
                ))}
              </div>
            </>
          )}

          {tab === "consistency" && (
            <div className="space-y-3">
              {analysis.consistency?.status === "done" && conflicts.length === 0 && <p className="text-sm text-stone-600">No conflicts found.</p>}
              {conflicts.map((c, i) => (
                <div key={i} className="rounded-md border border-stone-200 p-3 text-sm">
                  <p className="font-medium text-stone-900"><span className="uppercase text-xs text-stone-500 mr-2">{c.kind}</span>{c.description}</p>
                  <p className="mt-1 text-stone-700 italic">{qLabel(c.a.question_number)}: &ldquo;{c.a.quote}&rdquo;</p>
                  <p className="text-stone-700 italic">{qLabel(c.b.question_number)}: &ldquo;{c.b.quote}&rdquo;</p>
                </div>
              ))}
            </div>
          )}

          {tab === "candor" && (
            <div className="space-y-3">
              <p className="rounded-md bg-yellow-50 px-3 py-2 text-xs font-semibold text-yellow-800">
                {CANDOR_LABEL}. For the firm only; never part of the motion, the letter or the people export.
              </p>
              {analysis.candor?.status === "done" && candor.length === 0 && <p className="text-sm text-stone-600">Nothing flagged.</p>}
              {candor.map((c, i) => (
                <div key={i} className="text-sm border-l-2 border-yellow-300 pl-3">
                  <p className="text-stone-700 italic">{qLabel(c.question_number)}: &ldquo;{c.quote}&rdquo;</p>
                  <p className="text-stone-800">{c.reason}</p>
                </div>
              ))}
            </div>
          )}
        </div>
      </div>
    </div>
  );
}
