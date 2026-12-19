# pdf.redact.v1

Proposed. Make a redacted copy of a PDF on a matter before it is produced. Provided by togavsu-pdf, which opens its
redaction tool for the person who asked; consumed by discovery. One provider per firm. The core change that brokers
it is C4 in discovery's docs/PRD-2.md, filed in the core's CONTRIBUTOR-GAPS.md.

The redacted copy is always a new core file on the same matter. The provider never changes, replaces or adds a
version to the original file, and the consumer never sends file bytes: both sides read and write files through the
core with the forwarded context token, so the matter's ethical wall applies to the person who asked.

## Operations the provider serves

- **redact** `{ "file_id": "<core file id of the PDF to redact>", "matter_id": "..." }` returns
  `{ "file_id": "<core file id of the redacted copy>" }`. The copy is a PDF filed on `matter_id`, visible to the
  same people as the original, named after the original with " (redacted)" before the extension. The provider
  returns only once the copy exists. When the person closes the tool without saving any redaction, the provider
  answers `nothing_redacted` and files nothing. Errors add `not_pdf` (the file is not a PDF the provider can
  read), `wrong_matter` (the file is not on `matter_id`) and `nothing_redacted`. A repeated `request_id` returns
  the same `file_id` and files no second copy.

## Events (provider to consumer)

None. The consumer records the copy from the operation's result.

## Consumer rules

- The consumer keeps every copy it receives with the original's id and the `request_id`, and a production stamps
  the newest copy in place of the original. The original's producibility mark still decides whether the file may
  be produced.
- When no provider is linked (the core answers `contract_unlinked`) or the consumer lacks `contracts:call`, the
  consumer tells staff in plain words that redaction needs togavsu-pdf installed and linked, and offers nothing
  else in its place.
