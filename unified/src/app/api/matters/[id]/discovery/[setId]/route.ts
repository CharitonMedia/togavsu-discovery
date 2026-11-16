import { requireDiscoveryApi } from "@/lib/discovery/api-auth";
import { NextRequest, NextResponse } from "next/server";
import { db, pool } from "@/lib/db";
import { discoverySets, discoveryQuestions, discoveryEntities, discoverySupplements, matters } from "@/lib/schema";
import { and, eq, asc } from "drizzle-orm";
import { latestFirmAnswers, partyLabel } from "@/lib/discovery/firm-review";
import { getPrivilegeLog } from "@/lib/discovery/privilege-log";

/** Values extract-metadata emits for discovery_type (prompts/extract-metadata.md). */
const DISCOVERY_TYPES = ["interrogatories", "rfp", "mixed"];

/**
 * GET /api/matters/[id]/discovery/[setId]
 * Returns full discovery set detail including all questions.
 * Staff/attorney auth required. Includes objection fields (staff view).
 */
export async function GET(
  _request: NextRequest,
  { params }: { params: Promise<{ id: string; setId: string }> },
) {
  const gate = await requireDiscoveryApi();
  if ("response" in gate) return gate.response;
  const role = gate.role;

  const { id: matterId, setId } = await params;

  // Verify matter exists
  const [matter] = await db
    .select({ id: matters.id, clientPosition: matters.clientPosition })
    .from(matters)
    .where(eq(matters.id, matterId));

  if (!matter) {
    return NextResponse.json({ error: "Matter not found" }, { status: 404 });
  }

  // Get discovery set
  const [set] = await db
    .select()
    .from(discoverySets)
    .where(eq(discoverySets.id, setId));

  if (!set || set.matterId !== matterId) {
    return NextResponse.json({ error: "Discovery set not found" }, { status: 404 });
  }

  // Get all questions ordered by sortOrder
  const questions = await db
    .select()
    .from(discoveryQuestions)
    .where(eq(discoveryQuestions.discoverySetId, setId))
    .orderBy(asc(discoveryQuestions.sortOrder), asc(discoveryQuestions.createdAt));

  // Client supplements (Rule 56.01(e)); read-only on the set page until Stage 4.
  const supplements = await db
    .select()
    .from(discoverySupplements)
    .where(eq(discoverySupplements.discoverySetId, setId))
    .orderBy(asc(discoverySupplements.createdAt));

  // Stage 4: latest firm answer per question, and the set's privilege claims.
  const firmAnswers = await latestFirmAnswers(pool, questions.map((q) => q.id));
  const privilegeLog = await getPrivilegeLog(setId);

  // For opposing_answers, also fetch entities
  let entities: Array<{
    id: string;
    entityName: string;
    entityType: string | null;
    context: string | null;
    firstMentionedIn: string | null;
    mentionCount: number | null;
    contactInfo: unknown;
    flags: unknown;
    role: string | null;
    contactId: string | null;
  }> = [];

  if (set.setType === "opposing_answers") {
    entities = await db
      .select({
        id: discoveryEntities.id,
        entityName: discoveryEntities.entityName,
        entityType: discoveryEntities.entityType,
        context: discoveryEntities.context,
        firstMentionedIn: discoveryEntities.firstMentionedIn,
        mentionCount: discoveryEntities.mentionCount,
        contactInfo: discoveryEntities.contactInfo,
        flags: discoveryEntities.flags,
        role: discoveryEntities.role,
        contactId: discoveryEntities.contactId,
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
      discoveryTypeOverride: set.discoveryTypeOverride,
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
      approvedForClientAt: set.approvedForClientAt?.toISOString() ?? null,
      approvedForClientBy: set.approvedForClientBy,
      clientFormDocumentId: set.clientFormDocumentId,
      responseServedAt: set.responseServedAt?.toISOString() ?? null,
      responseServedBy: set.responseServedBy,
      firmReviewDoneAt: set.firmReviewDoneAt?.toISOString() ?? null,
      firmReviewDoneBy: set.firmReviewDoneBy,
      attorneyApprovedAt: set.attorneyApprovedAt?.toISOString() ?? null,
      attorneyApprovedBy: set.attorneyApprovedBy,
      // {{party}} for library objections: matters.client_position, else "Responding party".
      clientPosition: matter.clientPosition,
      partyLabel: partyLabel(matter.clientPosition),
      parsedText: set.parsedText,
    },
    entities: entities.map((e) => ({
      id: e.id,
      entityName: e.entityName,
      entityType: e.entityType,
      context: e.context,
      firstMentionedIn: e.firstMentionedIn,
      mentionCount: e.mentionCount,
      contactInfo: e.contactInfo,
      flags: e.flags,
      role: e.role,
      contactId: e.contactId,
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
      // Latest firm version (discovery_firm_answers); null until staff write one.
      firmAnswer: firmAnswers.get(q.id)?.text ?? null,
      firmAnswerVersion: firmAnswers.get(q.id)?.version ?? null,
      comeBack: q.comeBack,
      privilegeClaims: privilegeLog
        .filter((p) => p.questionId === q.id)
        .map((p) => ({
          id: p.id,
          privType: p.privType,
          basis: p.basis,
          withheldDate: p.withheldDate,
          author: p.author,
          recipients: p.recipients,
          description: p.description,
          createdBy: p.createdBy,
          createdAt: p.createdAt.toISOString(),
        })),
      sortOrder: q.sortOrder,
      supplements: supplements
        .filter((s) => s.questionId === q.id)
        .map((s) => ({
          id: s.id,
          text: s.text,
          files: s.files,
          createdAt: s.createdAt.toISOString(),
          createdByClient: s.createdByClient,
          firmText: s.firmText,
          firmNotes: s.firmNotes,
          reviewedBy: s.reviewedBy,
          reviewedAt: s.reviewedAt?.toISOString() ?? null,
        })),
    })),
  });
}

/**
 * PATCH /api/matters/[id]/discovery/[setId]
 * Update discovery set fields or individual question fields.
 * Staff/attorney auth required.
 *
 * Body options:
 * - { field: "simplified_text" | "attorney_notes" | ..., value: string, questionId: string }
 * - { setFields: { documentTitle?, servingParty?, ... } }
 */
export async function PATCH(
  request: NextRequest,
  { params }: { params: Promise<{ id: string; setId: string }> },
) {
  const gate = await requireDiscoveryApi();
  if ("response" in gate) return gate.response;
  const role = gate.role;

  const { id: matterId, setId } = await params;

  // Verify matter exists
  const [matter] = await db
    .select({ id: matters.id })
    .from(matters)
    .where(eq(matters.id, matterId));

  if (!matter) {
    return NextResponse.json({ error: "Matter not found" }, { status: 404 });
  }

  // Verify set exists and belongs to matter
  const [set] = await db
    .select({
      id: discoverySets.id,
      matterId: discoverySets.matterId,
      status: discoverySets.status,
      approvedForClientAt: discoverySets.approvedForClientAt,
    })
    .from(discoverySets)
    .where(eq(discoverySets.id, setId));

  if (!set || set.matterId !== matterId) {
    return NextResponse.json({ error: "Discovery set not found" }, { status: 404 });
  }

  const body = await request.json();

  // Update a question field
  if (body.questionId && body.field) {
    const allowedFields: Record<string, keyof typeof discoveryQuestions.$inferInsert> = {
      simplified_text: "simplifiedText",
      attorney_notes: "attorneyNotes",
      is_objectionable: "isObjectionable",
      objection_grounds: "objectionGrounds",
      objection_text: "objectionText",
      objection_note: "objectionNote",
      attorney_override: "attorneyOverride",
      // Stage 4 "Come back to this". The firm answer is POST .../questions/[qid]/firm-answer
      // (versioned); attorney_edited_answer is no longer written.
      come_back: "comeBack",
      // Shown to the client in the portal as "Hint: ..." (staff label: "Hint shown to client").
      validation_hint: "validationHint",
    };

    const dbField = allowedFields[body.field];
    if (!dbField) {
      return NextResponse.json({ error: `Invalid field: ${body.field}` }, { status: 400 });
    }

    const updated = await db
      .update(discoveryQuestions)
      .set({ [dbField]: body.value, updatedAt: new Date() })
      .where(and(eq(discoveryQuestions.id, body.questionId), eq(discoveryQuestions.discoverySetId, setId)))
      .returning({ id: discoveryQuestions.id });
    if (updated.length === 0) {
      return NextResponse.json({ error: "Question not found in this set" }, { status: 404 });
    }

    // Any question edit during staff review voids "Approved for client"; staff re-approve.
    // After share the stamp is the audit record and stays.
    const approvalCleared = set.status === "staff_review" && !!set.approvedForClientAt;
    if (approvalCleared) {
      await db
        .update(discoverySets)
        .set({ approvedForClientAt: null, approvedForClientBy: null, updatedAt: new Date() })
        .where(eq(discoverySets.id, setId));
    }

    return NextResponse.json({ success: true, approvalCleared });
  }

  // Update set-level fields
  if (body.setFields) {
    const allowedSetFields: Record<string, string> = {
      documentTitle: "documentTitle",
      servingParty: "servingParty",
      dateServed: "dateServed",
      responseDeadline: "responseDeadline",
      discoveryType: "discoveryType",
      // Staff correction of the detected type; null clears it. Reprocessing never touches it.
      discoveryTypeOverride: "discoveryTypeOverride",
    };

    if ("discoveryTypeOverride" in body.setFields) {
      const v = body.setFields.discoveryTypeOverride;
      if (v !== null && !DISCOVERY_TYPES.includes(v)) {
        return NextResponse.json(
          { error: `discoveryTypeOverride must be one of ${DISCOVERY_TYPES.join(", ")} or null` },
          { status: 400 },
        );
      }
    }

    const updates: Record<string, unknown> = { updatedAt: new Date() };
    for (const [key, value] of Object.entries(body.setFields)) {
      if (allowedSetFields[key]) {
        updates[allowedSetFields[key]] = value;
      }
    }

    await db
      .update(discoverySets)
      .set(updates)
      .where(eq(discoverySets.id, setId));

    return NextResponse.json({ success: true });
  }

  return NextResponse.json({ error: "No valid update provided" }, { status: 400 });
}
