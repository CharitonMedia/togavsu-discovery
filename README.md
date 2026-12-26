# Togavsu Discovery

This module connects only to the Togavsu core and makes no direct connections to outside services.

A Togavsu marketplace module (`discovery`). Handles written discovery on a matter: requests served on the firm's client, the client's answers, firm review, objections, privilege, the served response, and answers received from the other side with their analysis. It also handles producibility, exhibit numbers and production sets. It follows the RogsRFP approach Patrick used, which started from a document already on the matter.

The spec is [docs/SPEC.md](docs/SPEC.md), from section 8 of the Togavsu modules PRD, batch 2. Build rules are in [AGENTS.md](AGENTS.md).

## PDF stamping

Exhibit stamps and Bates numbers are drawn in pure Go inside the module binary
(`internal/pdfstamp`, built on [pdfcpu](https://github.com/pdfcpu/pdfcpu), Apache-2.0).
The stamp goes on a new copy of the file; the original stays untouched. The image is
built on Ubuntu 26.04 and runs from an empty (`scratch`) base that holds only the CA
certificates, the time zone database, an empty `/tmp` and the module binary: no C
library and no outside program to install, for tests or for the module.

License: Same as Togavsu; see LICENSE.
