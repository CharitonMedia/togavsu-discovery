/**
 * POST notify ("Share to client portal"): the first share needs approved_for_client_at.
 * Auth gate, db, client lookup and email are stubbed.
 */
import { beforeEach, describe, expect, it, vi } from "vitest";

vi.mock("@/lib/discovery/api-auth", () => ({ requireDiscoveryApi: vi.fn() }));
vi.mock("@/lib/db", () => ({ db: { select: vi.fn(), update: vi.fn() } }));
vi.mock("@/lib/discovery/matter-client", () => ({ getMatterClient: vi.fn() }));
vi.mock("@/lib/email", () => ({ sendEmail: vi.fn() }));

import { NextRequest } from "next/server";
import { requireDiscoveryApi } from "@/lib/discovery/api-auth";
import { db } from "@/lib/db";
import { getMatterClient } from "@/lib/discovery/matter-client";
import { sendEmail } from "@/lib/email";
import { POST } from "../route";

const MATTER_ID = "4cc9ad61-0caa-4c82-8610-ddc9ff064a25";
const SET_ID = "aaaaaaaa-bbbb-4ccc-8ddd-eeeeeeeeeeee";

let setRow: Record<string, unknown>;
let updated: Record<string, unknown> | null;

function call() {
  const req = new NextRequest(`http://localhost/api/matters/${MATTER_ID}/discovery/${SET_ID}/notify`, { method: "POST" });
  return POST(req, { params: Promise.resolve({ id: MATTER_ID, setId: SET_ID }) });
}

beforeEach(() => {
  vi.clearAllMocks();
  updated = null;
  setRow = {
    id: SET_ID,
    matterId: MATTER_ID,
    status: "staff_review",
    approvedForClientAt: null,
    documentTitle: "First Interrogatories",
    sourceFilename: "rogs.pdf",
    responseDeadline: null,
  };
  vi.mocked(requireDiscoveryApi).mockResolvedValue({
    staff: { authUserId: "auth-1" },
    role: "attorney",
    agent: false,
    actorLabel: "staff-1",
  } as never);
  // select #1 = matter, select #2 = set
  let n = 0;
  vi.mocked(db.select as unknown as () => unknown).mockImplementation(() => ({
    from: () => ({ where: async () => (n++ === 0 ? [{ id: MATTER_ID }] : [setRow]) }),
  }));
  vi.mocked(db.update as unknown as () => unknown).mockImplementation(() => ({
    set: (v: Record<string, unknown>) => {
      updated = v;
      return { where: async () => undefined };
    },
  }));
  vi.mocked(getMatterClient).mockResolvedValue({ contactId: "c1", fullName: "Pat Example", email: "pat@example.test" });
  vi.mocked(sendEmail).mockResolvedValue({ status: "sent" } as never);
});

describe("POST notify approval gate", () => {
  it("409 with a clear message when a staff_review set is not approved", async () => {
    const res = await call();
    expect(res.status).toBe(409);
    expect((await res.json()).error).toMatch(/Approve for client first/);
    expect(updated).toBeNull();
    expect(sendEmail).not.toHaveBeenCalled();
  });

  it("shares an approved set: sent_to_client, staff_reviewed stamped, email sent", async () => {
    setRow.approvedForClientAt = new Date("2026-10-29T15:00:00Z");
    const res = await call();
    expect(res.status).toBe(200);
    expect(updated).toMatchObject({ status: "sent_to_client", staffReviewedBy: "auth-1" });
    expect(sendEmail).toHaveBeenCalledWith(expect.objectContaining({ to: "pat@example.test" }));
  });

  it("resend from sent_to_client is not gated", async () => {
    setRow.status = "sent_to_client";
    const res = await call();
    expect(res.status).toBe(200);
    expect(updated).not.toHaveProperty("staffReviewedAt");
  });
});
