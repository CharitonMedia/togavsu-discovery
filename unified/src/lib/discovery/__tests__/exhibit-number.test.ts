import { describe, it, expect } from "vitest";
import { sideFromClientPosition, renderExhibitNumber } from "../exhibit-number";

describe("sideFromClientPosition", () => {
  it("maps petitioner and plaintiff to numerals", () => {
    expect(sideFromClientPosition("petitioner")).toBe("numerals");
    expect(sideFromClientPosition("plaintiff")).toBe("numerals");
  });
  it("maps respondent and defendant to letters", () => {
    expect(sideFromClientPosition("respondent")).toBe("letters");
    expect(sideFromClientPosition("defendant")).toBe("letters");
  });
  it("returns null for null/undefined", () => {
    expect(sideFromClientPosition(null)).toBeNull();
    expect(sideFromClientPosition(undefined)).toBeNull();
  });
  it("returns null for an unrecognized value", () => {
    expect(sideFromClientPosition("intervenor")).toBeNull();
  });
});

describe("renderExhibitNumber — numerals", () => {
  it("renders the ordinal's decimal string", () => {
    expect(renderExhibitNumber("numerals", 1)).toBe("1");
    expect(renderExhibitNumber("numerals", 10)).toBe("10");
    expect(renderExhibitNumber("numerals", 100)).toBe("100");
  });
});

describe("renderExhibitNumber — letters (bijective base-26)", () => {
  it("renders single letters A..Z", () => {
    expect(renderExhibitNumber("letters", 1)).toBe("A");
    expect(renderExhibitNumber("letters", 26)).toBe("Z");
  });
  it("rolls over Z -> AA and continues AB", () => {
    expect(renderExhibitNumber("letters", 27)).toBe("AA");
    expect(renderExhibitNumber("letters", 28)).toBe("AB");
  });
  it("rolls over AZ -> BA", () => {
    expect(renderExhibitNumber("letters", 52)).toBe("AZ");
    expect(renderExhibitNumber("letters", 53)).toBe("BA");
  });
  it("rolls over ZZ -> AAA", () => {
    expect(renderExhibitNumber("letters", 702)).toBe("ZZ");
    expect(renderExhibitNumber("letters", 703)).toBe("AAA");
  });
});

describe("renderExhibitNumber — invalid ordinal", () => {
  it("throws on ordinal < 1", () => {
    expect(() => renderExhibitNumber("numerals", 0)).toThrow();
    expect(() => renderExhibitNumber("letters", -1)).toThrow();
  });
  it("throws on a non-integer ordinal", () => {
    expect(() => renderExhibitNumber("numerals", 1.5)).toThrow();
  });
});
