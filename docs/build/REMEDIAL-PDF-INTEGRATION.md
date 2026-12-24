# Proposed module assignment: Discovery to PDF redaction integration

Task ID: `b3-remedial-discovery-pdf`.

Planning only. No product code until the exact task contract is locked and approved.

## Scope

Make Discovery consume the real `pdf.redact.v1` provider and file its redacted derivative in the core matter folder. This covers the active redaction operation, not a reconstruction of historical Discovery sessions.

## Acceptance

1. Discovery resolves the real PDF provider through the module contract registry; fixture-only provider tests are insufficient.
2. An authorized synthetic redaction creates a new derivative core file in the correct matter folder, linked to the original by the supported file relationship; original bytes and version remain unchanged.
3. Derivative defaults to `shared_with_client=false`; staff can later use the one core Share with Client switch. No `AttorneyOnly` second veto or separate sharing control.
4. Provider errors, invalid requests and denied access are visible; no partial derivative is filed and retry does not duplicate a completed derivative.
5. An end-to-end test installs actual Discovery and PDF modules and verifies the real contract, derivative hash, file link and private default.

## Non-goals

No historical Discovery session reconstruction, new privilege model, live client data, release publication or deployment.
