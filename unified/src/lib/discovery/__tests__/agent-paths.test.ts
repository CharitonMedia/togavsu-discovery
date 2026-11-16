import { describe, it, expect } from "vitest";
import { isAgentBearerPath } from "../agent-paths";

const B = "Bearer abc";
describe("isAgentBearerPath", () => {
  it("allows the three prefixes with Bearer", () => {
    expect(isAgentBearerPath("/api/discovery/tier1-run", B)).toBe(true);
    expect(isAgentBearerPath("/api/discovery", B)).toBe(true);
    expect(isAgentBearerPath("/api/matters/123/discovery/456/process", B)).toBe(true);
    expect(isAgentBearerPath("/api/settings/inference", B)).toBe(true);
    expect(isAgentBearerPath("/api/settings/inference/x", B)).toBe(true);
  });
  it("rejects without Bearer", () => {
    expect(isAgentBearerPath("/api/discovery/x", null)).toBe(false);
    expect(isAgentBearerPath("/api/discovery/x", "Basic abc")).toBe(false);
  });
  it("rejects other paths", () => {
    expect(isAgentBearerPath("/api/settings/users", B)).toBe(false);
    expect(isAgentBearerPath("/api/settings/inference-evil", B)).toBe(false);
    expect(isAgentBearerPath("/api/discoveryx", B)).toBe(false);
    expect(isAgentBearerPath("/api/matters/1/documents", B)).toBe(false);
    expect(isAgentBearerPath("/api/matters/1/discovery-x", B)).toBe(false);
    expect(isAgentBearerPath("/api/portal/discovery/sets", B)).toBe(false);
    expect(isAgentBearerPath("/api/matters/a/b/discovery", B)).toBe(false);
  });
  it("allows the bug-report API", () => {
    expect(isAgentBearerPath("/api/bug-reports", B)).toBe(true);
    expect(isAgentBearerPath("/api/bug-reports/BUG-032", B)).toBe(true);
    expect(isAgentBearerPath("/api/bug-reports/32/x", B)).toBe(false);
    expect(isAgentBearerPath("/api/bug-reportsx", B)).toBe(false);
  });
});
