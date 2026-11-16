// PROPRIETARY — EXCLUDED FROM STANDALONE PRODUCT EXPORT

/**
 * PII Stripper — replaces identifying information with consistent dummy values.
 * Same real entity always maps to same dummy entity within a single document.
 */

import { createHash } from "crypto";

interface EntityMapping {
  original: string;
  replacement: string;
  type: string;
}

interface StrippedResult {
  text: string;
  analysis: Record<string, unknown> | null;
  entityMapHash: string;
}

const DUMMY_PEOPLE = [
  "John Smith", "Jane Smith", "Jack Smith", "Suzie Smith",
  "Tom Tailor", "Mary Tailor", "Bob Jones", "Alice Jones",
  "Mike Brown", "Sarah Brown", "Dave Wilson", "Lisa Wilson",
  "Chris Davis", "Amy Davis", "James Miller", "Kate Miller",
];

const DUMMY_ADDRESSES = [
  "1234 Main St, Anytown, MO 63501",
  "5678 State Ave, Springfield, MO 65801",
  "9012 Oak Dr, Jefferson City, MO 65101",
  "3456 Elm Blvd, Columbia, MO 65201",
  "7890 Pine Ln, St. Louis, MO 63101",
  "2345 Maple Ct, Kansas City, MO 64101",
];

const DUMMY_EMAILS = [
  "john.smith@gmail.com", "jane.smith@gmail.com",
  "jack.smith@gmail.com", "suzie.smith@gmail.com",
  "tom.tailor@gmail.com", "mary.tailor@gmail.com",
  "bob.jones@gmail.com", "alice.jones@gmail.com",
];

const DUMMY_PHONES = [
  "(555) 555-0001", "(555) 555-0002", "(555) 555-0003",
  "(555) 555-0004", "(555) 555-0005", "(555) 555-0006",
];

const DUMMY_ORGS = [
  "Acme Corp", "Smith & Associates", "Regional Services Inc",
  "Midwest Holdings LLC", "Central Partners", "First National Group",
];

// Patterns for detecting PII in raw text
const SSN_PATTERN = /\b\d{3}-\d{2}-\d{4}\b/g;
const PHONE_PATTERN = /\(?\d{3}\)?[-.\s]?\d{3}[-.\s]?\d{4}/g;
const EMAIL_PATTERN = /[a-zA-Z0-9._%+-]+@[a-zA-Z0-9.-]+\.[a-zA-Z]{2,}/g;
const CASE_NUMBER_PATTERN = /\b\d{2}[A-Z]{2}-[A-Z]{2}\d{5}\b/g;
const ACCOUNT_PATTERN = /\b\d{4,}[-\s]?\d{4,}\b/g;

export function stripPII(
  text: string,
  analysis: Record<string, unknown> | null,
  entities: Array<{ entityName: string; entityType: string | null; contactInfo: Record<string, unknown> | null }>,
): StrippedResult {
  const mappings: EntityMapping[] = [];
  let nameIdx = 0;
  let addrIdx = 0;
  let emailIdx = 0;
  let phoneIdx = 0;
  let orgIdx = 0;
  const entityMap = new Map<string, string>();

  // Build entity mappings from known entities
  for (const entity of entities) {
    if (entityMap.has(entity.entityName)) continue;

    let replacement: string;
    const type = (entity.entityType || "person").toLowerCase();

    if (type === "person") {
      replacement = DUMMY_PEOPLE[nameIdx % DUMMY_PEOPLE.length];
      nameIdx++;
    } else if (type === "organization") {
      replacement = DUMMY_ORGS[orgIdx % DUMMY_ORGS.length];
      orgIdx++;
    } else if (type === "address") {
      replacement = DUMMY_ADDRESSES[addrIdx % DUMMY_ADDRESSES.length];
      addrIdx++;
    } else {
      replacement = DUMMY_PEOPLE[nameIdx % DUMMY_PEOPLE.length];
      nameIdx++;
    }

    entityMap.set(entity.entityName, replacement);
    mappings.push({ original: entity.entityName, replacement, type });

    // Map contact info too
    if (entity.contactInfo) {
      for (const [key, value] of Object.entries(entity.contactInfo)) {
        if (!value || typeof value !== "string") continue;
        if (entityMap.has(value)) continue;

        if (key.toLowerCase().includes("email")) {
          const emailReplacement = DUMMY_EMAILS[emailIdx % DUMMY_EMAILS.length];
          entityMap.set(value, emailReplacement);
          emailIdx++;
        } else if (key.toLowerCase().includes("phone")) {
          const phoneReplacement = DUMMY_PHONES[phoneIdx % DUMMY_PHONES.length];
          entityMap.set(value, phoneReplacement);
          phoneIdx++;
        } else if (key.toLowerCase().includes("address")) {
          const addrReplacement = DUMMY_ADDRESSES[addrIdx % DUMMY_ADDRESSES.length];
          entityMap.set(value, addrReplacement);
          addrIdx++;
        }
      }
    }
  }

  // Apply entity replacements to text (longest first to avoid partial matches)
  let strippedText = text;
  const sortedEntries = Array.from(entityMap.entries()).sort((a, b) => b[0].length - a[0].length);
  for (const [original, replacement] of sortedEntries) {
    strippedText = strippedText.split(original).join(replacement);
  }

  // Replace remaining PII patterns not caught by entity mapping
  strippedText = strippedText.replace(SSN_PATTERN, "XXX-XX-XXXX");
  strippedText = strippedText.replace(CASE_NUMBER_PATTERN, "XX-XXXX-XXXXX");
  strippedText = strippedText.replace(ACCOUNT_PATTERN, (match) => {
    if (entityMap.has(match)) return entityMap.get(match)!;
    return "XXXX-XXXX";
  });

  // Replace emails not already mapped
  strippedText = strippedText.replace(EMAIL_PATTERN, (match) => {
    if (entityMap.has(match)) return entityMap.get(match)!;
    const r = DUMMY_EMAILS[emailIdx % DUMMY_EMAILS.length];
    emailIdx++;
    return r;
  });

  // Replace phone numbers not already mapped
  strippedText = strippedText.replace(PHONE_PATTERN, (match) => {
    if (entityMap.has(match)) return entityMap.get(match)!;
    const r = DUMMY_PHONES[phoneIdx % DUMMY_PHONES.length];
    phoneIdx++;
    return r;
  });

  // Strip PII from analysis JSON too
  let strippedAnalysis: Record<string, unknown> | null = null;
  if (analysis) {
    let analysisStr = JSON.stringify(analysis);
    for (const [original, replacement] of sortedEntries) {
      analysisStr = analysisStr.split(original).join(replacement);
    }
    analysisStr = analysisStr.replace(SSN_PATTERN, "XXX-XX-XXXX");
    analysisStr = analysisStr.replace(CASE_NUMBER_PATTERN, "XX-XXXX-XXXXX");
    strippedAnalysis = JSON.parse(analysisStr);
  }

  // Hash the mapping for audit (not the mapping itself)
  const mapStr = JSON.stringify(mappings);
  const entityMapHash = createHash("sha256").update(mapStr).digest("hex");

  return {
    text: strippedText,
    analysis: strippedAnalysis,
    entityMapHash,
  };
}
