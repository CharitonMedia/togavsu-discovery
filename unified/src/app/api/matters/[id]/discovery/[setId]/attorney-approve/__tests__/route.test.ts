/** POST attorney-approve: role attorney only; the transition itself is lib/discovery/firm-review. */
import { beforeEach, describe, expect, it, vi } from "vitest";

vi.mock("@/lib/discovery/api-auth", () => ({ requireDiscoveryApi: vi.fn() }));
vi.mock("@/lib/db", () => ({ pool: {} }));
vi.mock("@/lib/discovery/firm-review", async (orig) => ({
  ...(await orig<typeof import("@/lib/discovery/firm-review")>()),
  approveSet: vi.fn(),
}));

import { NextRequest } from "next/server";
import { requireDiscoveryApi } from "@/lib/discovery/api-auth";
import { approveSet } from "@/lib/discovery/firm-review";
import { POST } from "../route";

const MATTER_ID = "4cc9ad61-0caa-4c82-8610-ddc9ff064a25";
const SET_ID = "aaaaaaaa-bbbb-4ccc-8ddd-eeeeeeeeeeee";

const call = () =>
  POST(new NextRequest(`http://localhost/api/matters/${MATTER_ID}/discovery/${SET_ID}/attorney-approve`, { method: "POST" }), {
    params: Promise.resolve({ id: MATTER_ID, setId: SET_ID }),
  });
const asRole = (role: string, agent = false) =>
  vi.mocked(requireDiscoveryApi).mockResolvedValue({ staff: agent ? null : { id: "s1" }, role, agent, actorLabel: agent ? "agent" : "s1" } as never);

beforeEach(() => {
  vi.clearAllMocks();
  vi.mocked(approveSet).mockResolvedValue({ ok: true, already: false, at: new Date("2026-10-29T20:00:00Z") });
});

describe("POST attorney-approve role gate", () => {
  it("403 for a paralegal; nothing changes", async () => {
    asRole("paralegal");
    const res = await call();
    expect(res.status).toBe(403);
    expect(approveSet).not.toHaveBeenCalled();
  });

  it("an attorney approves", async () => {
    asRole("attorney");
    const res = await call();
    expect(res.status).toBe(200);
    expect(await res.json()).toMatchObject({ status: "ready", alreadyApproved: false });
    expect(approveSet).toHaveBeenCalledWith({}, { matterId: MATTER_ID, setId: SET_ID, actor: "s1" });
  });

  it("the agent token acts as attorney", async () => {
    asRole("attorney", true);
    expect((await call()).status).toBe(200);
    expect(approveSet).toHaveBeenCalledWith({}, expect.objectContaining({ actor: "agent" }));
  });

  it("409 passes through before firm review done", async () => {
    asRole("attorney");
    vi.mocked(approveSet).mockResolvedValue({ ok: false, status: 409, error: "Attorney approval comes after Firm review done" });
    expect((await call()).status).toBe(409);
  });
});
