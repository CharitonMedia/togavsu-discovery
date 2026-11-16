/**
 * Paths where middleware lets an `Authorization: Bearer` request through with
 * no session cookie. The ROUTE verifies the token (requireDiscoveryApi /
 * requireAdminOrAgentApi in api-auth.ts); this only skips the cookie redirect.
 * Keep it to exactly these prefixes. Edge-safe: no imports.
 */
const AGENT_PATH =
  /^\/api\/(discovery(\/|$)|matters\/[^/]+\/discovery(\/|$)|settings\/inference(\/|$)|conflict-check\/?$|bug-reports(\/[^/]+)?\/?$)/;

export function isAgentBearerPath(pathname: string, authorization: string | null): boolean {
  return !!authorization && authorization.startsWith("Bearer ") && AGENT_PATH.test(pathname);
}
