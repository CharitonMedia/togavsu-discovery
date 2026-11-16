import { NextRequest, NextResponse } from "next/server";
import { requireDiscoveryApi } from "@/lib/discovery/api-auth";
import { db } from "@/lib/db";
import { documents, discoverySets, discoveryQuestions, discoveryEntities } from "@/lib/schema";
import { eq } from "drizzle-orm";
import { readFile } from "fs/promises";
import { parseDocument, extractDefinitionsAndInstructions } from "@/lib/discovery/parse-document";
import { processQuestions } from "@/lib/discovery/process-questions";
import { processAnalysis } from "@/lib/discovery/process-analysis";
import { sendEmail } from "@/lib/email";
import { saveToTrainingCorpus } from "@/lib/discovery/training-corpus";
import { getRecipients } from "@/lib/discovery/get-recipients";
import { getFirmSettings } from "@/lib/firm-settings";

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
 * POST /api/discovery/[setId]/process
 * Standalone process endpoint — works for both matter-linked and MyCase-linked sets.
 */
export async function POST(
  _request: NextRequest,
  { params }: { params: Promise<{ setId: string }> },
) {
  const gate = await requireDiscoveryApi();
  if ("response" in gate) return gate.response;
  const role = gate.role;

  const { setId } = await params;
  const firm = await getFirmSettings();

  const [set] = await db
    .select()
    .from(discoverySets)
    .where(eq(discoverySets.id, setId));

  if (!set) {
    return NextResponse.json({ error: "Discovery set not found" }, { status: 404 });
  }

  if (!["uploaded", "error", "parsed"].includes(set.status)) {
    return NextResponse.json(
      { error: `Cannot process: status is "${set.status}". Only "uploaded", "error", or "parsed" sets can be processed.` },
      { status: 400 },
    );
  }

  // Clean up stale data from previous failed processing
  if (set.status === "error" || set.status === "parsed") {
    await db.delete(discoveryQuestions).where(eq(discoveryQuestions.discoverySetId, setId));
    await db.delete(discoveryEntities).where(eq(discoveryEntities.discoverySetId, setId));
  }

  // For batch imports, files are listed in analysis.files
  // For single imports, sourceDocumentId points to the file
  const analysisData = set.analysis as Record<string, unknown> | null;
  const isBatch = analysisData?.batchImport === true;
  const batchFiles = (analysisData?.files as Array<{ filePath: string; filename: string; dbDocId: string }>) || [];

  if (!isBatch) {
    if (!set.sourceDocumentId) {
      return NextResponse.json({ error: "No source document linked" }, { status: 400 });
    }

    const [doc] = await db
      .select({ fileRef: documents.fileRef, fileName: documents.displayName })
      .from(documents)
      .where(eq(documents.id, set.sourceDocumentId));

    if (!doc?.fileRef) {
      return NextResponse.json({ error: "Source file not found on disk" }, { status: 400 });
    }
    // Store for use in background processing
    batchFiles.push({ filePath: doc.fileRef, filename: doc.fileName || set.sourceFilename, dbDocId: set.sourceDocumentId });
  } else if (batchFiles.length === 0) {
    return NextResponse.json({ error: "Batch import has no files listed" }, { status: 400 });
  }

  await db
    .update(discoverySets)
    .set({ status: "processing", processingError: null, updatedAt: new Date() })
    .where(eq(discoverySets.id, setId));

  const responsePromise = NextResponse.json({
    success: true,
    discoverySetId: setId,
    status: "processing",
    message: "Processing started. This page will update when complete.",
  });

  // Fire-and-forget background processing
  (async () => {
    try {
      // Parse all files (single or batch) and concatenate
      const parsedParts: string[] = [];
      for (const file of batchFiles) {
        const buffer = await readFile(file.filePath);
        const text = await parseDocument(buffer, file.filename);
        if (batchFiles.length > 1) {
          parsedParts.push(`\n===== FILE: ${file.filename} =====\n${text}`);
        } else {
          parsedParts.push(text);
        }
      }
      const parsedText = parsedParts.join("\n");
      const filename = set.sourceFilename;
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
      const detailUrl = `${baseUrl}/matters/${set.matterId}/discovery/${setId}`;
      const docLabel = set.sourceFilename;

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

        const docTitle = updatedSet?.documentTitle || docLabel;

        await notifyStaff(
          `Discovery questions extracted — ${docTitle}`,
          `Discovery questions have been extracted and are ready for staff review.\n\nDocument: ${docTitle}\nQuestions extracted: ${questionCount}\nSource: MyCase import\n\nReview: ${detailUrl}\n\n— ${firm.firmShortName} Portal`,
        );

        console.log(`[DISCOVERY] Processing complete: ${questionCount} questions from ${filename}`);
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

        const docTitle = updatedSet?.documentTitle || docLabel;
        const reportLine = reportDocumentId
          ? `Report PDF: ${baseUrl}/documents/${reportDocumentId}/view`
          : "Report PDF: not generated (see the set page)";

        await notifyStaff(
          `Discovery analysis ready — ${docTitle}`,
          `Opposing party discovery responses have been analyzed.\n\nDocument: ${docTitle}\nPeople found: ${entityCount}\nFlags: ${flagCount}\nSource: MyCase import\n\n${reportLine}\nView analysis: ${detailUrl}\n\n— ${firm.firmShortName} Portal`,
        );

        console.log(`[DISCOVERY] Analysis complete: ${entityCount} people, ${flagCount} flags from ${filename}`);

        // Training corpus save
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
              discoveryType: set.discoveryType || null,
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
        .set({ status: "error", processingError: errorMessage, updatedAt: new Date() })
        .where(eq(discoverySets.id, setId));
    }
  })();

  return responsePromise;
}
