// Extracted instructions/definitions often repeat their own "INSTRUCTIONS" /
// "DEFINITIONS" heading; callers that print their own heading strip it.
export function stripLeadingHeading(text: string, word: string): string {
  return text.trim().replace(new RegExp(`^${word}[:.]?\\s*\\n`, "i"), "").trim();
}
