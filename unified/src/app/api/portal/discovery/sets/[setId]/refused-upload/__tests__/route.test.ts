/**
 * POST .../refused-upload: the portal refused an over-100 MB file client-side.
 * The route emails Patrick and Erin (getRecipients) with client, matter number,
 * question number, file name and size. db/session/recipients/sendEmail are
 * stubbed; the real notifyUploadRefused builds the mail.
 */
import { beforeEach, describe, expect, it, vi } from "vitest";

vi.mock("@/lib/discovery/rfp-portal-auth", () => ({ getAuthedClient: vi.fn() }));
vi.mock("@/lib/discovery/set-portal-auth", () => ({ loadDiscoverySetForClient: vi.fn() }));
vi.mock("@/lib/rate-limit", () => ({
  rateLimitAsync: vi.fn(async () => ({ allowed: true, remaining: 1, resetAt: 0 })),
}));
vi.mock("@/lib/email", () => ({ sendEmail: vi.fn(async () => ({ status: "sent" })) }));
vi.mock("@/lib/discovery/get-recipients", () => ({
  getRecipients: vi.fn(async () => ["patrick@example.invalid", "erin@example.invalid"]),
}));
const selectQueue: unknown[][] = [];
vi.mock("@/db", () => {
  const chain = { from: () => chain, where: () => Promise.resolve(selectQueue.shift() ?? []) };
  return { db: { select: () => chain } };
});

import { NextRequest } from "next/server";
import { getAuthedClient } from "@/lib/discovery/rfp-portal-auth";
import { loadDiscoverySetForClient } from "@/lib/discovery/set-portal-auth";
import { sendEmail } from "@/lib/email";
import { POST } from "../route";

const SET_ID = "11111111-2222-4333-8444-555555555555";
const Q_ID = "22222222-3333-4444-8555-666666666666";
const ctx = { params: Promise.resolve({ setId: SET_ID }) };
const post = (body: unknown) =>
  POST(
    new NextRequest(`http://127.0.0.1/api/portal/discovery/sets/${SET_ID}/refused-upload`, {
      method: "POST",
      body: JSON.stringify(body),
    }),
    ctx,
  );

beforeEach(() => {
  vi.clearAllMocks();
  selectQueue.length = 0;
  vi.mocked(getAuthedClient).mockResolvedValue({
    ok: true,
    ctx: { userId: "u1", userEmail: "client@example.invalid", contactId: "c1" },
  });
  vi.mocked(loadDiscoverySetForClient).mockResolvedValue({ id: SET_ID, matterId: "m1" } as never);
});

describe("refused-upload", () => {
  it("emails each recipient with client, matter, question, file and size", async () => {
    // question lookup, then clientAndMatter: contact, matter
    selectQueue.push([{ questionNumber: "7" }], [{ fullName: "Pat Example" }], [{ internalNumber: "2026-4619" }]);
    const res = await post({ questionId: Q_ID, fileName: "video-scan.pdf", size: 157_286_400 });
    expect(res.status).toBe(200);
    const calls = vi.mocked(sendEmail).mock.calls.map((c) => c[0]);
    expect(calls.map((c) => c.to)).toEqual(["patrick@example.invalid", "erin@example.invalid"]);
    expect(calls[0].subject).toBe("Discovery upload too large: Pat Example, 2026-4619");
    for (const s of ["Pat Example", "2026-4619", "Question: 7", "video-scan.pdf", "150.0 MB"]) {
      expect(calls[0].text).toContain(s);
    }
  });

  it("rejects a bad body and a question from another set, and sends nothing", async () => {
    expect((await post({ questionId: "nope", fileName: "a.pdf", size: 1 })).status).toBe(400);
    expect((await post({ questionId: Q_ID, size: 1 })).status).toBe(400);
    selectQueue.push([]);
    expect((await post({ questionId: Q_ID, fileName: "a.pdf", size: 1 })).status).toBe(404);
    expect(sendEmail).not.toHaveBeenCalled();
  });

  it("needs a client session and a visible set", async () => {
    vi.mocked(getAuthedClient).mockResolvedValueOnce({ ok: false, status: 401 });
    expect((await post({})).status).toBe(401);
    vi.mocked(loadDiscoverySetForClient).mockResolvedValueOnce(null);
    expect((await post({ questionId: Q_ID, fileName: "a.pdf", size: 1 })).status).toBe(404);
  });
});
