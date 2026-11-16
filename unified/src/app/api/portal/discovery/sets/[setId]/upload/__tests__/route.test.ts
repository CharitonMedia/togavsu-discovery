/**
 * POST /api/portal/discovery/sets/[setId]/upload (streamed, stage 3).
 * Boundaries are stubbed (session, set lookup, db, rate limit, path, persist,
 * staff mail); the real streamToFile and the real magic-byte classifier run
 * against a temp dir with the REAL 100 MiB limit: a ~95 MB fictitious PDF
 * streams through, a ~105 MB one is cut off with 413, the partial file is
 * removed, and the office is emailed.
 */
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { promises as fs } from "node:fs";
import os from "node:os";
import path from "node:path";

vi.mock("@/lib/discovery/rfp-portal-auth", () => ({ getAuthedClient: vi.fn() }));
vi.mock("@/lib/discovery/set-portal-auth", () => ({
  CLIENT_EDITABLE_STATUSES: ["sent_to_client", "in_progress"],
  loadDiscoverySetForClient: vi.fn(),
  canSupplement: (s: { status: string; responseServedAt: Date | null }) =>
    s.status === "submitted" && s.responseServedAt != null,
}));
vi.mock("@/lib/rate-limit", () => ({
  rateLimitAsync: vi.fn(async () => ({ allowed: true, remaining: 1, resetAt: 0 })),
  RATE_LIMITS: { portalUpload: { limit: 90, windowMs: 300_000 } },
}));
vi.mock("@/lib/portal/storage", () => ({ reserveClientUploadPath: vi.fn() }));
vi.mock("@/lib/portal/persist-streamed-upload", () => ({ persistStreamedClientUpload: vi.fn() }));
vi.mock("@/lib/discovery/notify-staff", () => ({ notifyUploadRefused: vi.fn() }));

const selectQueue: unknown[][] = [];
const updates: unknown[] = [];
const inserts: unknown[] = [];
vi.mock("@/db", () => {
  const chain = { from: () => chain, where: () => Promise.resolve(selectQueue.shift() ?? []) };
  return {
    db: {
      select: () => chain,
      execute: async () => ({ rows: [{ n: 0, bytes: 0 }] }),
      update: () => ({ set: (v: unknown) => ({ where: async () => updates.push(v) }) }),
      insert: () => ({ values: async (v: unknown) => inserts.push(v) }),
    },
  };
});

import { NextRequest } from "next/server";
import { getAuthedClient } from "@/lib/discovery/rfp-portal-auth";
import { loadDiscoverySetForClient } from "@/lib/discovery/set-portal-auth";
import { reserveClientUploadPath } from "@/lib/portal/storage";
import { persistStreamedClientUpload } from "@/lib/portal/persist-streamed-upload";
import { notifyUploadRefused } from "@/lib/discovery/notify-staff";
import { DISCOVERY_FILE_TOO_LARGE_MESSAGE, MAX_PORTAL_DISCOVERY_FILE_BYTES } from "@/lib/upload-limits";
import { POST } from "../route";

const SET_ID = "11111111-2222-4333-8444-555555555555";
const Q_ID = "22222222-3333-4444-8555-666666666666";
const MATTER_ID = "33333333-4444-4555-8666-777777777777";
const MB = 1024 * 1024;

let tmpDir: string;
let reservedPath: string;

beforeEach(async () => {
  vi.clearAllMocks();
  selectQueue.length = 0;
  updates.length = 0;
  inserts.length = 0;
  tmpDir = await fs.mkdtemp(path.join(os.tmpdir(), "discovery-upload-test-"));
  reservedPath = path.join(tmpDir, "reserved.bin");
  vi.mocked(getAuthedClient).mockResolvedValue({
    ok: true,
    ctx: { userId: "u1", userEmail: "client@example.invalid", contactId: "c1" },
  });
  vi.mocked(loadDiscoverySetForClient).mockResolvedValue({
    id: SET_ID,
    matterId: MATTER_ID,
    status: "in_progress",
    responseServedAt: null,
  } as never);
  vi.mocked(reserveClientUploadPath).mockResolvedValue({ absolutePath: reservedPath, relativePath: "x" } as never);
  vi.mocked(persistStreamedClientUpload).mockResolvedValue({ visibleDocumentId: "doc-1", originalDocumentId: null } as never);
});
afterEach(async () => {
  await fs.rm(tmpDir, { recursive: true, force: true });
});

/** A fictitious PDF of `size` bytes, produced lazily in 1 MiB chunks (never held whole). */
function pdfStream(size: number): ReadableStream<Uint8Array> {
  let sent = 0;
  const chunk = new Uint8Array(MB);
  chunk.set(Buffer.from("%PDF-1.7 fictitious\n"));
  return new ReadableStream({
    pull(c) {
      if (sent >= size) return c.close();
      const n = Math.min(MB, size - sent);
      c.enqueue(sent === 0 ? chunk.slice(0, n) : new Uint8Array(n));
      sent += n;
    },
  });
}

function req(body: ReadableStream<Uint8Array>, qs: Record<string, string>) {
  const url = `http://127.0.0.1/api/portal/discovery/sets/${SET_ID}/upload?${new URLSearchParams(qs)}`;
  return new NextRequest(url, { method: "POST", body, duplex: "half" } as ConstructorParameters<typeof NextRequest>[1]);
}
const ctx = { params: Promise.resolve({ setId: SET_ID }) };
const question = { id: Q_ID, questionNumber: "4", clientAnswer: "see file", clientAnswerFiles: [] };

describe("discovery answer upload (streamed, 100 MiB)", () => {
  it("the limit is 100 MiB", () => {
    expect(MAX_PORTAL_DISCOVERY_FILE_BYTES).toBe(100 * MB);
  });

  it("a ~95 MB file streams to disk, is filed, and is tied to the question", async () => {
    selectQueue.push([question], [{ internalNumber: "2026-4619" }], [{ count: 2 }]);
    const res = await POST(req(pdfStream(95 * MB), { questionId: Q_ID, filename: "bank.pdf" }), ctx);
    expect(res.status).toBe(200);
    const body = await res.json();
    expect(body).toMatchObject({ documentId: "doc-1", fileName: "bank.pdf", fileSize: 95 * MB });
    expect((await fs.stat(reservedPath)).size).toBe(95 * MB);
    expect(vi.mocked(persistStreamedClientUpload).mock.calls[0][0]).toMatchObject({
      mimeType: "application/pdf",
      fileSize: 95 * MB,
    });
    expect(updates[0]).toMatchObject({
      clientAnswerFiles: [{ documentId: "doc-1", fileName: "bank.pdf", description: null }],
      answerState: "draft",
    });
    expect(inserts[0]).toMatchObject({ questionId: Q_ID, versionNumber: 3 });
    expect(notifyUploadRefused).not.toHaveBeenCalled();
  }, 60_000);

  it("a ~105 MB file is cut off at the limit: 413, partial file removed, office emailed", async () => {
    selectQueue.push([question], [{ internalNumber: "2026-4619" }]);
    const res = await POST(req(pdfStream(105 * MB), { questionId: Q_ID, filename: "scan.pdf" }), ctx);
    expect(res.status).toBe(413);
    expect((await res.json()).error).toBe(DISCOVERY_FILE_TOO_LARGE_MESSAGE);
    await expect(fs.stat(reservedPath)).rejects.toThrow();
    expect(persistStreamedClientUpload).not.toHaveBeenCalled();
    expect(vi.mocked(notifyUploadRefused).mock.calls[0][0]).toMatchObject({
      matterId: MATTER_ID,
      setId: SET_ID,
      questionNumber: "4",
      fileName: "scan.pdf",
    });
  }, 60_000);

  it("a declared Content-Length over the limit is refused before reading", async () => {
    selectQueue.push([question]);
    const url = `http://127.0.0.1/api/portal/discovery/sets/${SET_ID}/upload?questionId=${Q_ID}&filename=a.pdf`;
    const r = new NextRequest(url, {
      method: "POST",
      body: pdfStream(10),
      duplex: "half",
      headers: { "content-length": String(101 * MB) },
    } as ConstructorParameters<typeof NextRequest>[1]);
    const res = await POST(r, ctx);
    expect(res.status).toBe(413);
    expect(reserveClientUploadPath).not.toHaveBeenCalled();
    expect(notifyUploadRefused).toHaveBeenCalled();
  });

  it("content decides the type: an executable named .pdf is refused and removed", async () => {
    selectQueue.push([question], [{ internalNumber: "2026-4619" }]);
    const body = new ReadableStream<Uint8Array>({
      start(c) {
        c.enqueue(Buffer.from("MZ\x90\x00not a pdf"));
        c.close();
      },
    });
    const res = await POST(req(body, { questionId: Q_ID, filename: "x.pdf" }), ctx);
    expect(res.status).toBe(400);
    await expect(fs.stat(reservedPath)).rejects.toThrow();
  });

  it("answer uploads are refused once submitted; supplement uploads need served", async () => {
    vi.mocked(loadDiscoverySetForClient).mockResolvedValue({
      id: SET_ID, matterId: MATTER_ID, status: "submitted", responseServedAt: null,
    } as never);
    expect((await POST(req(pdfStream(10), { questionId: Q_ID, filename: "a.pdf" }), ctx)).status).toBe(400);
    expect(
      (await POST(req(pdfStream(10), { questionId: Q_ID, filename: "a.pdf", supplement: "1" }), ctx)).status,
    ).toBe(400);

    vi.mocked(loadDiscoverySetForClient).mockResolvedValue({
      id: SET_ID, matterId: MATTER_ID, status: "submitted", responseServedAt: new Date(),
    } as never);
    selectQueue.push([question], [{ internalNumber: "2026-4619" }]);
    const res = await POST(req(pdfStream(2048), { questionId: Q_ID, filename: "a.pdf", supplement: "1" }), ctx);
    expect(res.status).toBe(200);
    // Supplement mode files the document only; the answer and its history are untouched.
    expect(updates).toEqual([]);
    expect(inserts).toEqual([]);
  });
});
