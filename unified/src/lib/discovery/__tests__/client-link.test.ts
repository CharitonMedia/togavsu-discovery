import { describe, it, expect } from "vitest";
import { buildClientDiscoveryUrl } from "../client-link";

describe("buildClientDiscoveryUrl", () => {
  it("builds a sign-in link with an encoded next path", () => {
    expect(buildClientDiscoveryUrl("abc-123", "https://portal.nemolegal.com")).toBe(
      "https://portal.nemolegal.com/sign-in?next=%2Fdiscovery%2Fabc-123",
    );
  });
  it("trims trailing slashes on the base", () => {
    expect(buildClientDiscoveryUrl("x", "http://localhost:48090/")).toBe(
      "http://localhost:48090/sign-in?next=%2Fdiscovery%2Fx",
    );
  });
});
