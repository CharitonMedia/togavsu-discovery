#!/usr/bin/env python3
"""
Golden Rule letter to opposing counsel (PRD-rogs-rfp-discovery section 9.4).

Two modes, JSON on stdin, JSON result on stdout:

  make-template  {"outputPath", "firm": {name, address, phone, fax, email, attorney}}
      Writes templates/golden-rule-letter.docx once: firm letterhead in the page
      header (from firm_settings identity), body wording from the DocForge
      `golden-rule-letter` template, {{placeholders}} for each letter.

  fill           {"templatePath", "outputPath", "fields": {...}, "items": [...]}
      fields: date, via, recipient (multi-line), re_line, case_number,
              salutation, discovery_title
      items:  [{"label": "Interrogatory No. 3", "question": "...", "problem": "..."}]
"""

import json
import sys
from docx import Document
from docx.enum.text import WD_ALIGN_PARAGRAPH
from docx.shared import Pt, Inches

FONT = "Times New Roman"


def _run(p, text, bold=False, italic=False, size=12):
    r = p.add_run(text)
    r.bold = bold
    r.italic = italic
    r.font.name = FONT
    r.font.size = Pt(size)
    return r


def make_template(data):
    firm = data["firm"]
    doc = Document()
    sec = doc.sections[0]
    sec.left_margin = sec.right_margin = Inches(1)
    sec.top_margin = Inches(0.8)
    style = doc.styles["Normal"]
    style.font.name = FONT
    style.font.size = Pt(12)
    style.paragraph_format.space_after = Pt(0)

    # Letterhead: firm identity in the header, on every page.
    header = sec.header
    hp = header.paragraphs[0]
    hp.alignment = WD_ALIGN_PARAGRAPH.CENTER
    _run(hp, firm["name"], bold=True, size=16)
    for line in [", ".join(firm["address"].split("\n")),
                 "  |  ".join(x for x in [f"Phone {firm['phone']}" if firm.get("phone") else "",
                                           f"Fax {firm['fax']}" if firm.get("fax") else "",
                                           firm.get("email", "")] if x)]:
        p = header.add_paragraph()
        p.alignment = WD_ALIGN_PARAGRAPH.CENTER
        _run(p, line, size=10)
    rule = header.add_paragraph()
    _run(rule, "_" * 78, size=8)

    def para(text="", bold=False, space_after=12):
        p = doc.add_paragraph()
        p.paragraph_format.space_after = Pt(space_after)
        if text:
            _run(p, text, bold=bold)
        return p

    para("{{date}}")
    para("{{via}}")
    para("{{recipient}}")
    p = para(space_after=0)
    _run(p, "Re: ", bold=True)
    _run(p, "{{re_line}}")
    p = para()
    _run(p, "Case No.: ", bold=True)
    _run(p, "{{case_number}}")
    para("Dear {{salutation}}:")
    para("I have reviewed your client's answers to {{discovery_title}}. The answers listed "
         "below are unanswered or incomplete:")
    para("{{deficiency_list}}")
    para("As mistakes are occasionally made, please provide complete answers within seven (7) "
         "days to avoid the necessity of my filing additional motions and seeking sanctions.")
    para("Thank you for your prompt attention to this matter. If you have any questions, "
         "please contact my office.")
    para("Sincerely,", space_after=36)
    para(firm["attorney"], space_after=0)
    para("Attorney at Law")

    doc.save(data["outputPath"])
    return data["outputPath"]


def _set_text(p, text):
    """Replace a placeholder paragraph's text, keeping the first run's formatting; \\n = line break."""
    runs = p.runs
    for r in runs[1:]:
        r.text = ""
    first = runs[0] if runs else _run(p, "")
    lines = text.split("\n")
    first.text = lines[0]
    for line in lines[1:]:
        first.add_break()
        first.add_text(line)


def fill(data):
    doc = Document(data["templatePath"])
    fields = data.get("fields", {})
    items = data.get("items", [])

    for p in list(doc.paragraphs):
        if "{{deficiency_list}}" in p.text:
            for it in items:
                q = doc.add_paragraph()
                q.paragraph_format.space_after = Pt(0)
                q.paragraph_format.left_indent = Inches(0.5)
                _run(q, f"{it['label']}: ", bold=True)
                _run(q, it.get("question", ""))
                a = doc.add_paragraph()
                a.paragraph_format.space_after = Pt(12)
                a.paragraph_format.left_indent = Inches(0.5)
                _run(a, it.get("problem", ""), italic=True)
                p._p.addprevious(q._p)
                p._p.addprevious(a._p)
            p._p.getparent().remove(p._p)
            continue
        for key, val in fields.items():
            token = "{{" + key + "}}"
            if token in p.text:
                if p.text.strip() == token:
                    _set_text(p, str(val))
                else:
                    for r in p.runs:
                        if token in r.text:
                            r.text = r.text.replace(token, str(val))

    doc.save(data["outputPath"])
    return data["outputPath"]


if __name__ == "__main__":
    mode = sys.argv[1] if len(sys.argv) > 1 else "fill"
    payload = json.load(sys.stdin)
    path = make_template(payload) if mode == "make-template" else fill(payload)
    print(json.dumps({"success": True, "path": path}))
