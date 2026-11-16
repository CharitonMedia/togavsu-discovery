/**
 * Validate file magic bytes against the declared MIME type. Ported from the
 * legacy client portal (src/lib/validation.ts). Unknown types pass through;
 * the allowlist on the upload route is the primary gate.
 */
export function validateMagicBytes(buffer: Buffer, mimeType: string): boolean {
  switch (mimeType) {
    case "image/heic":
    case "image/heif":
    case "image/heic-sequence":
    case "image/heif-sequence":
      return isHeif(buffer);
    case "image/jpeg":
      return buffer.length >= 3 && buffer[0] === 0xff && buffer[1] === 0xd8 && buffer[2] === 0xff;
    case "image/png":
      return buffer.length >= 4 && buffer[0] === 0x89 && buffer[1] === 0x50 && buffer[2] === 0x4e && buffer[3] === 0x47;
    case "application/pdf":
      return buffer.length >= 4 && buffer[0] === 0x25 && buffer[1] === 0x50 && buffer[2] === 0x44 && buffer[3] === 0x46;
    case "application/vnd.openxmlformats-officedocument.wordprocessingml.document":
    case "application/zip":
      return buffer.length >= 4 && buffer[0] === 0x50 && buffer[1] === 0x4b && buffer[2] === 0x03 && buffer[3] === 0x04;
    default:
      return true; // Unknown types pass through
  }
}

/**
 * HEIC/HEIF detection (added for the veterans prep upload, PRD P0.13 — an
 * iPhone photo of a VA decision letter is a HEIC).
 *
 * HEIF is an ISO base media container, so there is no fixed byte-0 signature:
 * the file opens with a 4-byte big-endian box size, then the literal "ftyp",
 * then a 4-character brand. Sniffing the BRAND is the whole test — 'heic',
 * 'mif1' and friends are HEIF; 'mp42' or 'qt  ' in the same position is a
 * video in the same container family and must not pass as an image.
 */
const HEIF_BRANDS = new Set([
  "heic", // single image, HEVC
  "heix", // single image, HEVC 10-bit
  "heim", // multiview
  "heis",
  "hevc", // image sequence
  "hevx",
  "hevm",
  "hevs",
  "mif1", // generic HEIF image
  "msf1", // generic HEIF image sequence
]);

export function isHeif(buffer: Buffer): boolean {
  if (buffer.length < 12) return false;
  if (buffer.toString("latin1", 4, 8) !== "ftyp") return false;
  return HEIF_BRANDS.has(buffer.toString("latin1", 8, 12).toLowerCase());
}

/**
 * Identify a file from its leading bytes, ignoring both its extension and its
 * declared Content-Type. Returns a canonical MIME string, or null when the
 * content matches nothing known.
 *
 * `validateMagicBytes` above answers "does this content match what the client
 * SAID it is?" and passes unknown types through, which makes it a second gate
 * behind an allow-list. This answers "what IS this?", so a caller with no
 * trustworthy declared type — a raw streamed body, for instance — can gate on
 * content alone.
 */
export function sniffMagicBytes(buffer: Buffer): string | null {
  if (buffer.length >= 4 && buffer[0] === 0x25 && buffer[1] === 0x50 && buffer[2] === 0x44 && buffer[3] === 0x46) {
    return "application/pdf";
  }
  if (buffer.length >= 3 && buffer[0] === 0xff && buffer[1] === 0xd8 && buffer[2] === 0xff) {
    return "image/jpeg";
  }
  if (buffer.length >= 4 && buffer[0] === 0x89 && buffer[1] === 0x50 && buffer[2] === 0x4e && buffer[3] === 0x47) {
    return "image/png";
  }
  if (isHeif(buffer)) return "image/heic";
  return null;
}
