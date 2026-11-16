/**
 * Emailed link to a discovery set. Goes through /sign-in?next= so a signed-out
 * client lands on the set after login (the middleware redirect drops the target).
 * On the portal host /discovery/<id> rewrites to /portal/discovery/<id>.
 */
export function buildClientDiscoveryUrl(
  setId: string,
  base: string = process.env.PORTAL_MAGIC_LINK_BASE || "https://portal.nemolegal.com",
): string {
  return `${base.replace(/\/+$/, "")}/sign-in?next=${encodeURIComponent("/discovery/" + setId)}`;
}
