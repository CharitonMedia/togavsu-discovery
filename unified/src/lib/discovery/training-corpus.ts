// PROPRIETARY — EXCLUDED FROM STANDALONE PRODUCT EXPORT

/**
 * Training Corpus — saves PII-stripped discovery data to a separate database
 * for ML training purposes. Runs as a non-blocking background job after
 * processAnalysis completes.
 */

import postgres from "postgres";
import { stripPII } from "./pii-stripper";

const TRAINING_DB_URL = process.env.TRAINING_DATABASE_URL
  || process.env.DATABASE_URL?.replace(/\/[^/]+$/, "/discovery_training")
  || "";

let trainingDb: ReturnType<typeof postgres> | null = null;

function getTrainingDb() {
  if (!trainingDb) {
    if (!TRAINING_DB_URL) {
      throw new Error("No training database URL configured");
    }
    trainingDb = postgres(TRAINING_DB_URL, {
      ssl: false,
      max: 2,
    });
  }
  return trainingDb;
}

interface TrainingCorpusInput {
  sourceSetId: string;
  documentType: string;
  discoveryType: string | null;
  parsedText: string;
  analysis: Record<string, unknown> | null;
  entities: Array<{
    entityName: string;
    entityType: string | null;
    contactInfo: Record<string, unknown> | null;
  }>;
}

/**
 * Save a PII-stripped copy of discovery data to the training corpus.
 * This is a fire-and-forget operation — failures are logged but do not
 * affect the user-facing flow.
 */
export async function saveToTrainingCorpus(input: TrainingCorpusInput): Promise<void> {
  try {
    const db = getTrainingDb();

    const stripped = stripPII(input.parsedText, input.analysis, input.entities);

    await db`
      INSERT INTO training_corpus (
        source_set_id,
        document_type,
        discovery_type,
        stripped_text,
        stripped_analysis,
        entity_map_hash
      ) VALUES (
        ${input.sourceSetId}::uuid,
        ${input.documentType},
        ${input.discoveryType},
        ${stripped.text},
        ${stripped.analysis ? JSON.stringify(stripped.analysis) : null}::jsonb,
        ${stripped.entityMapHash}
      )
    `;

    console.log(`[TRAINING-CORPUS] Saved PII-stripped data for set ${input.sourceSetId}`);
  } catch (err) {
    // Non-blocking — log and continue
    console.error("[TRAINING-CORPUS] Failed to save:", err instanceof Error ? err.message : err);
  }
}
