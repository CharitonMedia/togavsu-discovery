import { describe, it, expect } from "vitest";
import {
  DISCOVERY_SUBDIR,
  sanitizeForFilesystem,
  buildRequestDirName,
  matterRootPath,
  requestRootPath,
  trackSubfolders,
} from "../rfp-paths";
import { matterFilesRoot } from "@/lib/matter-folder";

describe("sanitizeForFilesystem", () => {
  it("replaces spaces with hyphens", () => {
    expect(sanitizeForFilesystem("Smith John")).toBe("Smith-John");
  });
  it("strips illegal characters and collapses hyphens", () => {
    expect(sanitizeForFilesystem("Smith, John v. Smith, Jane - 2026")).toBe(
      "Smith-John-v.-Smith-Jane-2026",
    );
  });
  it("trims leading/trailing hyphens and dots", () => {
    expect(sanitizeForFilesystem("...hello...")).toBe("hello");
    expect(sanitizeForFilesystem("---foo---")).toBe("foo");
  });
  it("falls back to 'unnamed' for empty or all-illegal input", () => {
    expect(sanitizeForFilesystem("")).toBe("unnamed");
    expect(sanitizeForFilesystem("///")).toBe("unnamed");
  });
});

describe("buildRequestDirName", () => {
  it("zero-pads numeric request numbers to 3 digits", () => {
    expect(buildRequestDirName({ kind: "RFP", number: 1 })).toBe("RFP-001");
    expect(buildRequestDirName({ kind: "RFP", number: "12" })).toBe("RFP-012");
    expect(buildRequestDirName({ kind: "ROG", number: 7 })).toBe("ROG-007");
  });
  it("preserves lettered suffixes", () => {
    expect(buildRequestDirName({ kind: "RFP", number: "1A" })).toBe("RFP-001A");
    expect(buildRequestDirName({ kind: "RFP", number: 1, suffix: "B" })).toBe("RFP-001B");
  });
});

describe("matterRootPath / requestRootPath", () => {
  it("builds the Discovery subtree under the matter folder", () => {
    expect(matterRootPath({ internalNumber: "2026-CIV-4543" })).toBe(
      `${matterFilesRoot()}/2026-CIV-4543/${DISCOVERY_SUBDIR}`,
    );
  });
  it("maps track names to the correct folder", () => {
    const matterRoot = `${matterFilesRoot()}/2026-CIV-4543/${DISCOVERY_SUBDIR}`;
    expect(
      requestRootPath({ matterRoot, track: "rfp_served", requestDir: "RFP-001" }),
    ).toBe(`${matterRoot}/RFP-Served/RFP-001`);
    expect(
      requestRootPath({ matterRoot, track: "rogs_received", requestDir: "ROG-001" }),
    ).toBe(`${matterRoot}/Rogs-Received/ROG-001`);
  });
});

describe("trackSubfolders", () => {
  it("returns uploads/reviewed/withheld for served tracks", () => {
    expect(trackSubfolders("rfp_served")).toEqual(["uploads", "reviewed", "withheld"]);
    expect(trackSubfolders("rogs_served")).toEqual(["uploads", "reviewed", "withheld"]);
  });
  it("returns raw/sorted/processed for received tracks", () => {
    expect(trackSubfolders("rfp_received")).toEqual(["raw", "sorted", "processed"]);
    expect(trackSubfolders("rogs_received")).toEqual(["raw", "sorted", "processed"]);
  });
});
