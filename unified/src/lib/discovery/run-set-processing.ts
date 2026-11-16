import { db } from "@/lib/db";
import { discoverySets, discoveryEntities } from "@/lib/schema";
import { getMatterClient } from "@/lib/discovery/matter-client";
import { eq } from "drizzle-orm";
import { readFile } from "fs/promises";
import { parseDocument, extractDefinitionsAndInstructions } from "@/lib/discovery/parse-document";
import { processQuestions } from "@/lib/discovery/process-questions";
import { processAnalysis } from "@/lib/discovery/process-analysis";
import { saveAnalysisPdfDocument } from "@/lib/discovery/analysis-pdf";
import { sendEmail } from "@/lib/email";
// PROPRIETARY — EXCLUDED FROM STANDALONE PRODUCT EXPORT
import { saveToTrainingCorpus } from "@/lib/discovery/training-corpus";
import { getRecipients } from "@/lib/discovery/get-recipients";
import { getFirmSettings } from "@/lib/firm-settings";
import { resolveDocumentFilePath } from "@/lib/portal/storage";

type SetRow = typeof discoverySets.$inferSelect;

async function getClientName(matterId: string): Promise<string> {
  const client = await getMatterClient(matterId);
  return client?.fullName || "Unknown Client";
}

async function notifyStaff(subject: string, body: string): Promise<void> {
  const recipients = await getRecipients("");
  for (const to of recipients) {
    try {
      await sendEmail({ to, subject, text: body });
    } catch (err) {
      console.error(`[DISCOVERY] Failed to email ${to}:`, err);
    }
  }
}

/**
 * Mark a discovery set `processing`, then run parse -> extract/analyze ->
 * notify -> analysis PDF in the background (fire-and-forget). Resolves once
 * the set is marked; the UI polls the set GET for status. Failures land on the
 * set as status `error` + processingError.
 *
 * Shared by POST .../discovery/[setId]/process and POST .../discovery/from-document.
 * `fileRef` is the source document's file_ref (canonical "/…" or legacy "uploads/…").
 */
export async function startSetProcessing(set: SetRow, fileRef: string): Promise<void> {
  const setId = set.id;
  const matterId = set.matterId;
  const firm = await getFirmSettings();

  await db
    .update(discoverySets)
    .set({
      status: "processing",
      processingError: null,
      updatedAt: new Date(),
    })
    .where(eq(discoverySets.id, setId));

  // Fire-and-forget: run the actual processing
  (async () => {
    try {
      const filePath = resolveDocumentFilePath(fileRef);
      if (!filePath) throw new Error("Source file not found on disk");
      const buffer = await readFile(filePath);
      const filename = set.sourceFilename;

      // Pass 2: Convert to markdown (Claude CLI reads scanned PDFs natively)
      const parsedText = await parseDocument(buffer, filename);
      const { definitions, instructions } = extractDefinitionsAndInstructions(parsedText);

      await db
        .update(discoverySets)
        .set({
          parsedText,
          extractedDefinitions: definitions,
          extractedInstructions: instructions,
          status: "parsed",
          processedAt: new Date(),
          updatedAt: new Date(),
        })
        .where(eq(discoverySets.id, setId));

      const baseUrl = process.env.BETTER_AUTH_URL || "https://staff.nemolegal.com";
      const adminUrl = `${baseUrl}/matters/${matterId}/discovery/${setId}`;
      const clientName = await getClientName(matterId);

      if (set.setType === "questions_to_client") {
        const { questionCount } = await processQuestions({
          discoverySetId: setId,
          parsedText,
          definitions,
          instructions,
        });

        const [updatedSet] = await db
          .select({ documentTitle: discoverySets.documentTitle })
          .from(discoverySets)
          .where(eq(discoverySets.id, setId));

        const docTitle = updatedSet?.documentTitle || filename;

        await notifyStaff(
          `Discovery questions extracted — ${docTitle} — ${clientName}`,
          `Discovery questions have been extracted and are ready for staff review.\n\nDocument: ${docTitle}\nClient: ${clientName}\nQuestions extracted: ${questionCount}\n\nReview: ${adminUrl}\n\n— ${firm.firmShortName} Portal`,
        );

        console.log(`[DISCOVERY] Processing complete: ${questionCount} questions extracted from ${filename}`);

        // P0-8: render the extracted questions/objections to a PDF document on the matter
        try {
          const pdfDocId = await saveAnalysisPdfDocument(setId);
          console.log(`[DISCOVERY] Analysis PDF filed as document ${pdfDocId}`);
        } catch (pdfErr) {
          console.error(`[DISCOVERY] Analysis PDF generation failed:`, pdfErr);
        }
      }

      if (set.setType === "opposing_answers") {
        // Six passes + the report PDF (filed to the matter) run inside processAnalysis.
        const { entityCount, flagCount, reportDocumentId } = await processAnalysis({
          discoverySetId: setId,
          parsedText,
          definitions,
          instructions,
        });

        const [updatedSet] = await db
          .select({ documentTitle: discoverySets.documentTitle })
          .from(discoverySets)
          .where(eq(discoverySets.id, setId));

        const docTitle = updatedSet?.documentTitle || filename;
        const reportLine = reportDocumentId
          ? `Report PDF: ${baseUrl}/documents/${reportDocumentId}/view`
          : "Report PDF: not generated (see the set page)";

        await notifyStaff(
          `Discovery analysis ready — ${docTitle} — ${clientName}`,
          `Opposing party discovery responses have been analyzed.\n\nDocument: ${docTitle}\nClient: ${clientName}\nPeople found: ${entityCount}\nFlags: ${flagCount}\n\n${reportLine}\nView analysis: ${adminUrl}\n\n— ${firm.firmShortName} Portal`,
        );

        console.log(`[DISCOVERY] Analysis complete: ${entityCount} people, ${flagCount} flags from ${filename}`);

        // PROPRIETARY — EXCLUDED FROM STANDALONE PRODUCT EXPORT
        // Fire-and-forget: save PII-stripped copy to training corpus
        (async () => {
          try {
            const ents = await db
              .select()
              .from(discoveryEntities)
              .where(eq(discoveryEntities.discoverySetId, setId));

            const [freshSet] = await db
              .select({ analysis: discoverySets.analysis })
              .from(discoverySets)
              .where(eq(discoverySets.id, setId));

            await saveToTrainingCorpus({
              sourceSetId: setId,
              documentType: "opposing_answers",
              discoveryType: set.discoveryTypeOverride || set.discoveryType || null,
              parsedText,
              analysis: freshSet?.analysis as Record<string, unknown> | null,
              entities: ents.map((e) => ({
                entityName: e.entityName,
                entityType: e.entityType,
                contactInfo: e.contactInfo as Record<string, unknown> | null,
              })),
            });
          } catch (err) {
            console.error("[TRAINING-CORPUS] Background save failed:", err);
          }
        })();
      }
    } catch (err) {
      const errorMessage = err instanceof Error ? err.message : "Processing failed";
      console.error(`[DISCOVERY] Processing failed for set ${setId}:`, errorMessage);

      await db
        .update(discoverySets)
        .set({
          status: "error",
          processingError: errorMessage,
          updatedAt: new Date(),
        })
        .where(eq(discoverySets.id, setId));
    }
  })();
}
