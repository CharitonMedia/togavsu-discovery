/**
 * Shared TypeScript types for the civil RFP discovery module.
 * Shapes trace to DISCOVERY-STORAGE-SPEC.md v1.2 (manifest §8, matter-index §9,
 * privilege-log §5.2) and DISCOVERY-PROCESSING-SPEC.md v1.1 (§4.1 classifier
 * taxonomy).
 */

export type Track = "rfp_served" | "rfp_received" | "rogs_served" | "rogs_received";
export type RequestKind = "RFP" | "ROG";

export type ManifestStatus =
  | "incomplete"
  | "client-confirmed"
  | "firm-review"
  | "approved"
  | "produced";

export type UploadDisposition = "uploaded" | "reviewed" | "withheld" | "produced";

export type PrivilegeBasis =
  | "Attorney-Client Communication"
  | "Attorney Work Product"
  | "Joint Defense Privilege"
  | "Other";

/**
 * Doc-type taxonomy — PROCESSING-SPEC §4.1. A file may receive multiple tags.
 * "unknown" is the fallback when the classifier cannot assign.
 */
export type DocType =
  | "bank_statement"
  | "credit_card_statement"
  | "paystub"
  | "tax_return"
  | "retirement_plan"
  | "insurance_policy"
  | "loan_document"
  | "appraisal"
  | "financial_statement"
  | "correspondence"
  | "text_messages"
  | "social_media"
  | "photo"
  | "video"
  | "audio"
  | "medical_record"
  | "pharmacy_record"
  | "medical_authorization"
  | "legal_document"
  | "receipt"
  | "unknown";

export type ClassifierConfidence = "high" | "medium" | "low";

export interface AiQualityCheck {
  passed: boolean | null;
  notes: string | null;
}

export interface AiResponsivenessCheck {
  assessment: "responsive" | "partially_responsive" | "non_responsive" | "scope_flag" | null;
  notes: string | null;
  checked_at: string | null;
}

export interface PrivilegeFlag {
  flagged: boolean;
  basis: PrivilegeBasis | null;
  flagged_by: string | null;
  flagged_at: string | null;
  notes?: string | null;
  resolved: "withhold" | "produce" | null;
  resolved_by: string | null;
  resolved_at: string | null;
  privilege_log_entry: number | null;
}

export interface ManifestUpload {
  filename: string;
  uploaded_at: string;
  uploaded_by: string;
  disposition: UploadDisposition;
  ai_quality_check: AiQualityCheck;
  ai_responsiveness_check: AiResponsivenessCheck;
  privilege_flag: PrivilegeFlag;
  // Phase 2 §C1 — populated by runOcrGate after upload lands. Optional for
  // pre-OCR uploads and older manifests.
  needs_human_review?: boolean;
  ocr_sidecar_path?: string | null;
  // Phase 2 §C2 — populated by classifyFile after the OCR gate. Optional
  // until the classifier has assigned tags.
  doc_types?: DocType[];
  classifier_confidence?: ClassifierConfidence;
  classifier_notes?: string | null;
}

export interface ManifestClientConfirmation {
  confirmed: boolean;
  confirmed_at: string | null;
  additional_docs_noted: string | null;
}

export interface ManifestFirmReview {
  status: "pending" | "in_review" | "approved" | "rejected";
  reviewed_by: string | null;
  reviewed_at: string | null;
  approved_for_production: boolean;
}

export interface Manifest {
  request_id: string;
  track: Track;
  request_text: string | null;
  preamble_ref: string | null;
  status: ManifestStatus;
  uploads: ManifestUpload[];
  client_confirmation: ManifestClientConfirmation;
  firm_review: ManifestFirmReview;
  last_updated: string;
}

export interface MatterIndexRequestRef {
  request_id: string;
  status: ManifestStatus | string;
  activated_at: string;
}

export interface MatterIndexPreamble {
  rfp_served: string | null;
  rfp_received: string | null;
  rogs_served: string | null;
  rogs_received: string | null;
}

export interface MatterIndex {
  /** Live v3 matter id (matters.id uuid). */
  matter_id: string;
  /** matters.internal_number; null on indexes rebuilt without it. */
  internal_number: string | null;
  client_name: string;
  case_name: string;
  provisioned_at: string;
  preamble: MatterIndexPreamble;
  numbering_notes: Record<string, string>;
  rfp_served: MatterIndexRequestRef[];
  rfp_received: MatterIndexRequestRef[];
  rogs_served: MatterIndexRequestRef[];
  rogs_received: MatterIndexRequestRef[];
  privilege_log_entries: number;
  last_updated: string;
}

export interface PrivilegeEntry {
  entry_number: number;
  request_id: string;
  track: Track;
  filename: string;
  original_location: string;
  withheld_location: string;
  document_date: string | null;
  document_type: string | null;
  author: string | null;
  recipient: string | null;
  description: string;
  privilege_basis: PrivilegeBasis;
  withheld_by: string;
  withheld_at: string;
}

export interface PrivilegeLog {
  matter_id: string;
  client_name: string;
  case_name: string;
  last_updated: string;
  entries: PrivilegeEntry[];
}
