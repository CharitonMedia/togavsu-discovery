import { readFileSync } from "fs";
import { join } from "path";
import { callModelJson } from "./model-provider";

const PROMPT_PATH = join(process.cwd(), "src/lib/discovery/prompts/extract-metadata.md");

export interface ExtractedMetadata {
  documentTitle: string | null;
  discoveryType: string | null;
  servingParty: string | null;
  dateServed: string | null;
  responseDeadline: string | null;
}

interface RawMetadata {
  document_title: string | null;
  discovery_type: string | null;
  serving_party: string | null;
  date_served: string | null;
  response_deadline: string | null;
}

function parseMetadata(data: unknown): ExtractedMetadata {
  if (!data || typeof data !== "object") {
    throw new Error("Metadata extraction returned non-object");
  }

  const m = data as unknown as RawMetadata;

  return {
    documentTitle: typeof m.document_title === "string" ? m.document_title : null,
    discoveryType: typeof m.discovery_type === "string" ? m.discovery_type : null,
    servingParty: typeof m.serving_party === "string" ? m.serving_party : null,
    dateServed: typeof m.date_served === "string" ? m.date_served : null,
    responseDeadline: typeof m.response_deadline === "string" ? m.response_deadline : null,
  };
}

export async function extractMetadata(parsedText: string): Promise<ExtractedMetadata> {
  const systemPrompt = readFileSync(PROMPT_PATH, "utf-8");

  // Metadata only needs the first ~5000 chars (cover page + header)
  const truncated = parsedText.length > 5000
    ? parsedText.slice(0, 5000) + "\n\n[... remainder of document truncated for metadata extraction ...]"
    : parsedText;

  return callModelJson(
    {
      systemPrompt,
      userPrompt: `<document>\n${truncated}\n</document>`,
      model: "haiku",
      purpose: "discovery.metadata",
      timeoutMs: 300_000,
    },
    parseMetadata,
  );
}
