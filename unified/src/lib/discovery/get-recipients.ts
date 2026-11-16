/**
 * Recipients for discovery notification emails — the SINGLE source of truth for
 * the staff notification list (Settings Phase 1.5). Priority:
 *   1. env DISCOVERY_NOTIFY_RECIPIENTS (comma-separated) — deploy-time override.
 *   2. firm_settings.notification_recipients — the settings-managed firm list.
 *
 * v3 port note: the legacy per-matter matter_email_config table did not survive
 * the v3 cutover, so recipients are the firm defaults. Re-introduce per-matter
 * config if a v3 equivalent table lands (matterId is accepted for that future).
 */

import { getFirmSettings } from "@/lib/firm-settings";

export async function getRecipients(_matterId: string): Promise<string[]> {
  const env = process.env.DISCOVERY_NOTIFY_RECIPIENTS;
  if (env && env.trim().length > 0) {
    return env.split(",").map((s) => s.trim()).filter(Boolean);
  }
  const firm = await getFirmSettings();
  return firm.notificationRecipients;
}
