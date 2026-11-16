/**
 * Which documents can start a ROGs/RFP discovery set: PDF, DOC or DOCX.
 * Client-safe (no node imports): used by MatterDocsList and the from-document route.
 * Extension of the original file name or file_ref first (file_type is unreliable on
 * imports), mime_type as the fallback for extensionless names.
 */
const EXTS = new Set(["pdf", "doc", "docx"]);
const MIME_EXT: Record<string, string> = {
  "application/pdf": "pdf",
  "application/msword": "doc",
  "application/vnd.openxmlformats-officedocument.wordprocessingml.document": "docx",
};

type SourceDoc = {
  original_file_name?: string | null;
  file_ref?: string | null;
  mime_type?: string | null;
};

function baseName(name: string | null | undefined): string {
  return (name ?? "").trim().split(/[\\/]/).pop() ?? "";
}

function ext(name: string): string {
  const i = name.lastIndexOf(".");
  return i > 0 ? name.slice(i + 1).toLowerCase() : "";
}

/**
 * A file name ending in .pdf/.doc/.docx for this document (parseDocument picks its
 * parser from the extension), or null when the document isn't PDF/DOC/DOCX.
 */
export function discoverySourceFilename(doc: SourceDoc): string | null {
  const orig = baseName(doc.original_file_name);
  if (EXTS.has(ext(orig))) return orig;
  const ref = baseName(doc.file_ref);
  if (EXTS.has(ext(ref))) return ref;
  const fromMime = MIME_EXT[(doc.mime_type ?? "").toLowerCase()];
  return fromMime ? `${orig || "document"}.${fromMime}` : null;
}

export function isDiscoverySourceFile(doc: SourceDoc): boolean {
  return discoverySourceFilename(doc) !== null;
}
