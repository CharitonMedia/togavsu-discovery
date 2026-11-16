/**
 * Staff (Patrick + Erin, via getRecipients) emails raised by the client's side of
 * a discovery set: submit, supplement, an upload refused for size. One place so
 * every one of them names the client and the matter the same way. sendEmail never
 * throws; dev logs to email_log only (EMAIL_SENDING_DISABLED).
 */
import { eq } from "drizzle-orm";
import { db } from "@/db";
import { contacts, matters } from "@/db/schema";
import { sendEmail } from "@/lib/email";
import { getRecipients } from "@/lib/discovery/get-recipients";

/** Staff base URL: the one the existing discovery submit email already used. */
export function staffSetUrl(matterId: string, setId: string): string {
  const base = process.env.STAFF_PORTAL_URL || "https://staff.nemolegal.com";
  return `${base}/matters/${matterId}/discovery/${setId}`;
}

export async function clientAndMatter(
  contactId: string,
  matterId: string,
): Promise<{ clientName: string; matterNumber: string }> {
  const [c] = await db
    .select({ fullName: contacts.fullName })
    .from(contacts)
    .where(eq(contacts.id, contactId));
  const [m] = await db
    .select({ internalNumber: matters.internalNumber })
    .from(matters)
    .where(eq(matters.id, matterId));
  return {
    clientName: c?.fullName || "Unknown client",
    matterNumber: m?.internalNumber || matterId,
  };
}

export async function emailStaff(
  matterId: string,
  subject: string,
  text: string,
  context: string,
): Promise<void> {
  try {
    for (const to of await getRecipients(matterId)) {
      await sendEmail({ to, subject, text, context });
    }
  } catch (err) {
    console.error(`[discovery notify ${context}]`, err);
  }
}

export function formatMB(bytes: number): string {
  return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
}

/** A client file over the per-file limit: someone has to call them. */
export async function notifyUploadRefused(p: {
  contactId: string;
  matterId: string;
  setId: string;
  questionNumber: string;
  fileName: string;
  size: number;
}): Promise<void> {
  const { clientName, matterNumber } = await clientAndMatter(p.contactId, p.matterId);
  await emailStaff(
    p.matterId,
    `Discovery upload too large: ${clientName}, ${matterNumber}`,
    `${clientName} tried to upload a file that is over the portal's 100 MB limit for discovery answers. ` +
      `Please call or email them to arrange another way to get it.\n\n` +
      `Client: ${clientName}\nMatter: ${matterNumber}\nQuestion: ${p.questionNumber}\n` +
      `File: ${p.fileName}\nSize: ${formatMB(p.size)} (${p.size} bytes)\n\n` +
      `Set: ${staffSetUrl(p.matterId, p.setId)}`,
    "discovery.upload_refused",
  );
}
