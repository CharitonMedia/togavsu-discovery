# Togavsu Discovery

This module connects only to the Togavsu core and makes no direct connections to outside services.

A Togavsu marketplace module (`discovery`). Handles written discovery on a matter: requests served on the firm's client, the client's answers, firm review, objections, privilege, the served response, and answers received from the other side with their analysis. It also handles producibility, exhibit numbers and production sets. It follows the RogsRFP approach Patrick used, which started from a document already on the matter.

The spec is [docs/SPEC.md](docs/SPEC.md), from section 8 of the Togavsu modules PRD, batch 2. Build rules are in [AGENTS.md](AGENTS.md).

## Runtime dependency: PdfCraft

Exhibit stamps and Bates numbering run headlessly through **pdfcraft-cli 0.21.1**
([storytold/pdfcraft](https://github.com/storytold/pdfcraft), MIT and Apache-2.0).
The module image and CI install that pinned release and verify its `.asc` signature
against the ArtCraft Linux release signing key
(`2B76 741B 414A AD6C D33E  6312 13A0 05C0 B9D7 C3ED`). There is no hand-written
PDF parser or writer in this module.

Install the same pinned CLI for local tests:

```bash
bash scripts/ci/install-pdfcraft.sh
```

License: Same as Togavsu; see LICENSE.
