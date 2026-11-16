import { NextRequest, NextResponse } from "next/server";
import { requireDiscoveryApi } from "@/lib/discovery/api-auth";
import { db, pool } from "@/lib/db";
import {
  discoverySets,
  discoveryQuestions,
  discoveryEntities,
} from "@/lib/schema";
import { eq, asc } from "drizzle-orm";
import { latestFirmAnswers } from "@/lib/discovery/firm-review";

/**
 * GET /api/discovery/[setId]
 * Standalone discovery set detail — not nested under a matter.
 * Works for both matter-linked and MyCase-linked sets.
 */
export async function GET(
  _request: NextRequest,
  { params }: { params: Promise<{ setId: string }> },
) {
  const gate = await requireDiscoveryApi();
  if ("response" in gate) return gate.response;
  const role = gate.role;

  const { setId } = await params;

  const [set] = await db
    .select()
    .from(discoverySets)
    .where(eq(discoverySets.id, setId));

  if (!set) {
    return NextResponse.json({ error: "Discovery set not found" }, { status: 404 });
  }

  const questions = await db
    .select()
    .from(discoveryQuestions)
    .where(eq(discoveryQuestions.discoverySetId, setId))
    .orderBy(asc(discoveryQuestions.sortOrder), asc(discoveryQuestions.createdAt));

  const firmAnswers = await latestFirmAnswers(pool, questions.map((q) => q.id));

  let entities: Array<{
    id: string;
    entityName: string;
    entityType: string | null;
    role: string | null;
    context: string | null;
    firstMentionedIn: string | null;
    mentionCount: number | null;
    contactInfo: unknown;
    flags: unknown;
  }> = [];

  if (set.setType === "opposing_answers") {
    entities = await db
      .select({
        id: discoveryEntities.id,
        entityName: discoveryEntities.entityName,
        entityType: discoveryEntities.entityType,
        role: discoveryEntities.role,
        context: discoveryEntities.context,
        firstMentionedIn: discoveryEntities.firstMentionedIn,
        mentionCount: discoveryEntities.mentionCount,
        contactInfo: discoveryEntities.contactInfo,
        flags: discoveryEntities.flags,
      })
      .from(discoveryEntities)
      .where(eq(discoveryEntities.discoverySetId, setId));
  }

  return NextResponse.json({
    discoverySet: {
      id: set.id,
      matterId: set.matterId,
      setType: set.setType,
      sourceDocumentId: set.sourceDocumentId,
      sourceFilename: set.sourceFilename,
      status: set.status,
      discoveryType: set.discoveryType,
      documentTitle: set.documentTitle,
      servingParty: set.servingParty,
      dateServed: set.dateServed,
      responseDeadline: set.responseDeadline,
      extractedDefinitions: set.extractedDefinitions,
      extractedInstructions: set.extractedInstructions,
      processingError: set.processingError,
      analysis: set.analysis,
      createdBy: set.createdBy,
      createdAt: set.createdAt.toISOString(),
      updatedAt: set.updatedAt.toISOString(),
      staffReviewedAt: set.staffReviewedAt?.toISOString() ?? null,
      staffReviewedBy: set.staffReviewedBy,
      clientNotifiedAt: set.clientNotifiedAt?.toISOString() ?? null,
      clientSubmittedAt: set.clientSubmittedAt?.toISOString() ?? null,
      parsedText: set.parsedText,
    },
    entities: entities.map((e) => ({
      id: e.id,
      entityName: e.entityName,
      entityType: e.entityType,
      role: e.role,
      context: e.context,
      firstMentionedIn: e.firstMentionedIn,
      mentionCount: e.mentionCount,
      contactInfo: e.contactInfo,
      flags: e.flags,
    })),
    questions: questions.map((q) => ({
      id: q.id,
      questionNumber: q.questionNumber,
      originalText: q.originalText,
      simplifiedText: q.simplifiedText,
      questionType: q.questionType,
      isObjectionable: q.isObjectionable,
      objectionGrounds: q.objectionGrounds,
      objectionText: q.objectionText,
      objectionNote: q.objectionNote,
      subParts: q.subParts,
      answerType: q.answerType,
      validationHint: q.validationHint,
      clientAnswer: q.clientAnswer,
      clientAnswerFiles: q.clientAnswerFiles,
      answerState: q.answerState,
      validationStatus: q.validationStatus,
      validationMessage: q.validationMessage,
      validationDetails: q.validationDetails,
      attorneyNotes: q.attorneyNotes,
      attorneyOverride: q.attorneyOverride,
      firmAnswer: firmAnswers.get(q.id)?.text ?? null,
      firmAnswerVersion: firmAnswers.get(q.id)?.version ?? null,
      comeBack: q.comeBack,
      sortOrder: q.sortOrder,
    })),
  });
}
