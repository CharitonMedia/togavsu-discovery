/**
 * POST /api/matters/[id]/discovery/from-document: validation ladder, plus the
 * PDF/DOC/DOCX predicate it shares with MatterDocsList. Boundary modules
 * (auth gate, db, processing) are stubbed; the predicate and hasServableFile run for real.
 */
import { beforeEach, describe, expect, it, vi } from "vitest";

vi.mock("@/lib/discovery/api-auth", () => ({
  requireDiscoveryApi: vi.fn(),
}));

vi.mock("@/lib/db", () => ({
  pool: { query: vi.fn() },
  db: { insert: vi.fn() },
}));

vi.mock("@/lib/discovery/run-set-processing", () => ({
  startSetProcessing: vi.fn(),
}));

import { NextRequest, NextResponse } from "next/server";
import { requireDiscoveryApi } from "@/lib/discovery/api-auth";
import { db, pool } from "@/lib/db";
import { startSetProcessing } from "@/lib/discovery/run-set-processing";
import { discoverySourceFilename, isDiscoverySourceFile } from "@/lib/discovery/source-file-type";
import { POST } from "../route";

const MATTER_ID = "4cc9ad61-0caa-4c82-8610-ddc9ff064a25";
const OTHER_MATTER = "11111111-2222-4333-8444-555555555555";
const DOC_ID = "b53f6911-0410-4d85-aa2f-476014204cdc";
const SET_ID = "aaaaaaaa-bbbb-4ccc-8ddd-eeeeeeeeeeee";

const mockGate = vi.mocked(requireDiscoveryApi);
const mockQuery = vi.mocked(pool.query as unknown as (...a: unknown[]) => Promise<{ rows: unknown[] }>);
const mockInsert = vi.mocked(db.insert as unknown as (...a: unknown[]) => unknown);
const mockStart = vi.mocked(startSetProcessing);
let inserted: Record<string, unknown> | null;

function docRow(over: Record<string, unknown> = {}) {
  return {
    id: DOC_ID,
    matter_id: MATTER_ID,
    original_file_name: "acme-v-roe.docx",
    file_ref: "/mnt/storage/clients/2026-4619/5accb0f9-acme-v-roe.docx",
    mime_type: "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
    ...over,
  };
}

function call(body: unknown, matterId = MATTER_ID) {
  const req = new NextRequest(`http://localhost/api/matters/${matterId}/discovery/from-document`, {
    method: "POST",
    body: typeof body === "string" ? body : JSON.stringify(body),
    headers: { "content-type": "application/json" },
  });
  return POST(req, { params: Promise.resolve({ id: matterId }) });
}

beforeEach(() => {
  vi.clearAllMocks();
  inserted = null;
  mockGate.mockResolvedValue({
    staff: { email: "staff@example.test" },
    role: "attorney",
    agent: false,
    actorLabel: "staff-1",
  } as never);
  mockQuery.mockResolvedValue({ rows: [docRow()] });
  mockInsert.mockImplementation(() => ({
    values: (v: Record<string, unknown>) => {
      inserted = v;
      return { returning: async () => [{ id: SET_ID, ...v }] };
    },
  }));
  mockStart.mockResolvedValue(undefined);
});

describe("POST from-document", () => {
  it("returns the gate's response when unauthenticated", async () => {
    mockGate.mockResolvedValue({ response: NextResponse.json({ error: "no" }, { status: 401 }) });
    const res = await call({ documentId: DOC_ID, setType: "questions_to_client" });
    expect(res.status).toBe(401);
    expect(mockQuery).not.toHaveBeenCalled();
  });

  it("400 on missing/invalid documentId or bad JSON", async () => {
    expect((await call({ setType: "questions_to_client" })).status).toBe(400);
    expect((await call({ documentId: "x", setType: "questions_to_client" })).status).toBe(400);
    expect((await call("not json")).status).toBe(400);
    expect(mockQuery).not.toHaveBeenCalled();
  });

  it("400 on a setType outside the two allowed", async () => {
    expect((await call({ documentId: DOC_ID, setType: "criminal_packet" })).status).toBe(400);
    expect((await call({ documentId: DOC_ID })).status).toBe(400);
  });

  it("404 when the document is missing or on another matter", async () => {
    mockQuery.mockResolvedValueOnce({ rows: [] });
    expect((await call({ documentId: DOC_ID, setType: "questions_to_client" })).status).toBe(404);
    mockQuery.mockResolvedValueOnce({ rows: [docRow({ matter_id: OTHER_MATTER })] });
    expect((await call({ documentId: DOC_ID, setType: "questions_to_client" })).status).toBe(404);
    expect(mockInsert).not.toHaveBeenCalled();
  });

  it("400 when the document has no file", async () => {
    mockQuery.mockResolvedValueOnce({ rows: [docRow({ file_ref: "mycase_import_metadata_only" })] });
    expect((await call({ documentId: DOC_ID, setType: "opposing_answers" })).status).toBe(400);
    expect(mockInsert).not.toHaveBeenCalled();
  });

  it("400 when the document is not PDF/DOC/DOCX", async () => {
    mockQuery.mockResolvedValueOnce({
      rows: [docRow({ original_file_name: "photo.jpg", file_ref: "/mnt/storage/clients/x/photo.jpg", mime_type: "image/jpeg" })],
    });
    expect((await call({ documentId: DOC_ID, setType: "opposing_answers" })).status).toBe(400);
    expect(mockInsert).not.toHaveBeenCalled();
  });

  it("creates the set linked to the document and starts processing", async () => {
    const res = await call({ documentId: DOC_ID, setType: "opposing_answers" });
    expect(res.status).toBe(200);
    expect(await res.json()).toEqual({ setId: SET_ID });
    expect(inserted).toMatchObject({
      matterId: MATTER_ID,
      setType: "opposing_answers",
      sourceDocumentId: DOC_ID,
      sourceFilename: "acme-v-roe.docx",
      status: "uploaded",
      createdBy: "staff@example.test",
    });
    expect(mockStart).toHaveBeenCalledWith(expect.objectContaining({ id: SET_ID }), docRow().file_ref);
  });

  it("agent caller is recorded by actorLabel; legacy uploads/ refs are accepted", async () => {
    mockGate.mockResolvedValue({ staff: null, role: "attorney", agent: true, actorLabel: "agent" } as never);
    mockQuery.mockResolvedValueOnce({ rows: [docRow({ file_ref: "uploads/abc/rogs.pdf", original_file_name: "rogs.pdf" })] });
    const res = await call({ documentId: DOC_ID, setType: "questions_to_client" });
    expect(res.status).toBe(200);
    expect(inserted).toMatchObject({ createdBy: "agent", sourceFilename: "rogs.pdf" });
  });
});

describe("discovery source file predicate", () => {
  it("accepts pdf/doc/docx by original name, file_ref, or mime", () => {
    expect(isDiscoverySourceFile({ original_file_name: "A.PDF" })).toBe(true);
    expect(isDiscoverySourceFile({ original_file_name: "a.doc" })).toBe(true);
    expect(isDiscoverySourceFile({ original_file_name: "Served ROGs", file_ref: "/x/1-rogs.docx" })).toBe(true);
    expect(discoverySourceFilename({ original_file_name: "Served ROGs", mime_type: "application/pdf" })).toBe("Served ROGs.pdf");
  });

  it("rejects everything else", () => {
    expect(isDiscoverySourceFile({ original_file_name: "a.xlsx", file_ref: "/x/a.xlsx" })).toBe(false);
    expect(isDiscoverySourceFile({ original_file_name: "a.pdf.exe" })).toBe(false);
    expect(isDiscoverySourceFile({ original_file_name: ".pdf" })).toBe(false);
    expect(isDiscoverySourceFile({})).toBe(false);
  });

  it("prefers the original name over file_ref", () => {
    expect(discoverySourceFilename({ original_file_name: "rogs.pdf", file_ref: "/x/ab12-rogs.pdf" })).toBe("rogs.pdf");
  });
});
