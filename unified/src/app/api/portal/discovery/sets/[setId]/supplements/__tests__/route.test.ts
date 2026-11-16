/**
 * POST .../supplements (Rule 56.01(e)): only after submit AND response served;
 * attached files must be this client's uploads on this matter; never touches
 * the original answer (only an insert into discovery_supplements).
 */
import { beforeEach, describe, expect, it, vi } from "vitest";

vi.mock("@/lib/discovery/rfp-portal-auth", () => ({ getAuthedClient: vi.fn() }));
vi.mock("@/lib/discovery/set-portal-auth", () => ({
  loadDiscoverySetForClient: vi.fn(),
  canSupplement: (s: { status: string; responseServedAt: Date | null }) =>
    s.status === "submitted" && s.responseServedAt != null,
}));
vi.mock("@/lib/discovery/notify-staff", () => ({
  clientAndMatter: vi.fn(async () => ({ clientName: "Pat Example", matterNumber: "2026-4619" })),
  emailStaff: vi.fn(),
  staffSetUrl: () => "http://staff/x",
}));
const selectQueue: unknown[][] = [];
const inserted: unknown[] = [];
vi.mock("@/db", () => {
  const chain = { from: () => chain, where: () => Promise.resolve(selectQueue.shift() ?? []) };
  return {
    db: {
      select: () => chain,
      update: vi.fn(),
      insert: () => ({
        values: (v: unknown) => {
          inserted.push(v);
          return { returning: async () => [{ id: "s1", ...(v as object), createdAt: new Date() }] };
        },
      }),
    },
  };
});

import { NextRequest } from "next/server";
import { db } from "@/db";
import { getAuthedClient } from "@/lib/discovery/rfp-portal-auth";
import { loadDiscoverySetForClient } from "@/lib/discovery/set-portal-auth";
import { emailStaff } from "@/lib/discovery/notify-staff";
import { POST } from "../route";

const SET_ID = "11111111-2222-4333-8444-555555555555";
const Q_ID = "22222222-3333-4444-8555-666666666666";
const DOC_ID = "44444444-5555-4666-8777-888888888888";
const ctx = { params: Promise.resolve({ setId: SET_ID }) };
const post = (body: unknown) =>
  POST(
    new NextRequest(`http://127.0.0.1/api/portal/discovery/sets/${SET_ID}/supplements`, {
      method: "POST",
      body: JSON.stringify(body),
    }),
    ctx,
  );
const setWith = (status: string, responseServedAt: Date | null) =>
  vi.mocked(loadDiscoverySetForClient).mockResolvedValue({
    id: SET_ID, matterId: "m1", status, responseServedAt, documentTitle: "First Interrogatories",
  } as never);

beforeEach(() => {
  vi.clearAllMocks();
  selectQueue.length = 0;
  inserted.length = 0;
  vi.mocked(getAuthedClient).mockResolvedValue({
    ok: true,
    ctx: { userId: "u1", userEmail: "client@example.invalid", contactId: "c1" },
  });
});

describe("supplements route", () => {
  it("rejects before submit, and after submit until the response is served", async () => {
    setWith("in_progress", null);
    expect((await post({ questionId: Q_ID, text: "more" })).status).toBe(400);
    setWith("in_progress", new Date());
    expect((await post({ questionId: Q_ID, text: "more" })).status).toBe(400);
    setWith("submitted", null);
    expect((await post({ questionId: Q_ID, text: "more" })).status).toBe(400);
    expect(inserted).toEqual([]);
    expect(emailStaff).not.toHaveBeenCalled();
  });

  it("submitted + served: inserts a supplement, never updates the answer, emails staff", async () => {
    setWith("submitted", new Date());
    selectQueue.push([{ id: Q_ID, questionNumber: "3" }], [{ id: DOC_ID, name: "lease.pdf" }]);
    const res = await post({ questionId: Q_ID, text: "  Moved again in October  ", documentIds: [DOC_ID] });
    expect(res.status).toBe(200);
    expect(inserted[0]).toMatchObject({
      questionId: Q_ID,
      discoverySetId: SET_ID,
      text: "Moved again in October",
      files: [{ documentId: DOC_ID, fileName: "lease.pdf", description: null }],
      createdByClient: "client@example.invalid",
    });
    expect(db.update).not.toHaveBeenCalled();
    expect(vi.mocked(emailStaff).mock.calls[0][1]).toBe("Pat Example supplemented a discovery answer, 2026-4619");
  });

  it("refuses a file that is not this client's upload on this matter", async () => {
    setWith("submitted", new Date());
    selectQueue.push([{ id: Q_ID, questionNumber: "3" }], []);
    expect((await post({ questionId: Q_ID, text: "x", documentIds: [DOC_ID] })).status).toBe(400);
    expect(inserted).toEqual([]);
  });

  it("needs text or files", async () => {
    setWith("submitted", new Date());
    expect((await post({ questionId: Q_ID, text: "   " })).status).toBe(400);
  });
});
