#!/usr/bin/env python3
"""
Standalone Motion to Compel generator using python-docx.
Opens the template at templates/motion-to-compel.docx, fills in case data
and analysis results, writes the completed DOCX to the specified output path.

Input JSON schema (Stage 6: caption, parties and firm come from getCaptionData):
{
  "county": "Adair",
  "caseNumber": "26AB-DR00123",
  "clientName": "John Doe", "clientRole": "Petitioner",
  "opposingName": "Jane Doe", "opposingRole": "Respondent",
  "clientOnTop": true,
  "firm": {"name", "attorney", "barNumber", "address" (multi-line), "phone", "fax", "email"},
  "documentTitle": "Interrogatories, Set One",
  "discoveryType": "interrogatories",
  "deficiencies": [
    {"question_number": "1", "summary": "...", "completeness": "partial", "question_text": "..."}
  ],
  "objections": [
    {"question_number": "3", "grounds": "vague", "text": "...", "question_text": "...", "answer_text": "..."}
  ],
  "outputPath": "/tmp/motion.docx",
  "templatePath": "/mnt/claude-workspace/client-portal/templates/motion-to-compel.docx"
}
"""

import json
import sys
import copy
from datetime import datetime
from pathlib import Path

from docx import Document
from docx.shared import Pt
from docx.enum.text import WD_ALIGN_PARAGRAPH



def q_label(qnum, prefix="Interrogatory/Request"):
    """A bare number gets the generic prefix; "Interrogatory 3" already names its type."""
    return f"{prefix} {qnum}" if str(qnum)[:1].isdigit() else str(qnum)

def replace_in_runs(paragraph, old, new):
    """Replace text across runs in a paragraph, preserving formatting."""
    full = paragraph.text
    if old not in full:
        return False

    # Simple case: text is in a single run
    for run in paragraph.runs:
        if old in run.text:
            run.text = run.text.replace(old, new)
            return True

    # Complex case: text spans runs — rebuild
    new_full = full.replace(old, new)
    if paragraph.runs:
        # Keep first run's formatting, clear others
        fmt_run = paragraph.runs[0]
        for run in paragraph.runs:
            run.text = ""
        fmt_run.text = new_full
    return True


def replace_in_table(table, old, new):
    """Replace text in all cells of a table."""
    for row in table.rows:
        for cell in row.cells:
            for paragraph in cell.paragraphs:
                replace_in_runs(paragraph, old, new)


def add_list_paragraph(doc, text, insert_before_idx, style_source_para=None):
    """Insert a new paragraph with List Paragraph style before a given index."""
    p = doc.add_paragraph(style="List Paragraph")
    run = p.add_run(text)
    if style_source_para and style_source_para.runs:
        src = style_source_para.runs[0]
        run.font.name = src.font.name
        run.font.size = src.font.size
    else:
        run.font.name = "Times New Roman"
        run.font.size = Pt(12)
    return p


def generate_motion(data):
    template_path = data.get("templatePath")
    if not template_path or not Path(template_path).exists():
        raise FileNotFoundError(f"Template not found: {template_path}")

    doc = Document(template_path)

    blank = "________"
    county = data.get("county") or blank
    case_number = data.get("caseNumber") or blank
    deficiencies = data.get("deficiencies", [])
    objections = data.get("objections", [])
    doc_title = data.get("documentTitle", "Discovery Responses")
    firm = data.get("firm") or {}
    attorney = firm.get("attorney") or "Patrick Nolan"
    firm_name = firm.get("name") or "Nolan Law Firm, LLC"

    our_client = data.get("clientName") or blank
    opposing = data.get("opposingName") or blank
    our_role = data.get("clientRole") or "Petitioner/Respondent"
    their_role = data.get("opposingRole") or "Petitioner/Respondent"
    client_on_top = data.get("clientOnTop", True)
    top_name, top_role = (our_client, our_role) if client_on_top else (opposing, their_role)
    bottom_name, bottom_role = (opposing, their_role) if client_on_top else (our_client, our_role)

    # --- Replace placeholders in caption table ---
    # The table has specific underscore patterns in separate runs:
    #   Row 0: "IN THE CIRCUIT COURT OF " + "_____________" + " COUNTY"
    #   Row 1: "____________________" + ","  (petitioner name)
    #   Row 2: "Petitioner" / "  Case No. " + "_______________"
    #   Row 4: "_____________________" + ","  (respondent name)
    # Replace placeholders by directly finding runs with underscore patterns.
    # Use the XML tree to avoid merged-cell dedup issues.
    from lxml import etree
    nsmap = doc.element.nsmap
    w = nsmap.get('w', 'http://schemas.openxmlformats.org/wordprocessingml/2006/main')

    for table in doc.tables:
        for ri, row in enumerate(table.rows):
            for cell in row.cells:
                for p in cell.paragraphs:
                    for run in p.runs:
                        # County blank (13 underscores) in "...COUNTY" context
                        if run.text == "_____________" and "COUNTY" in p.text:
                            run.text = county
                        # Case number blank (15 underscores)
                        elif run.text == "_______________" and "Case No." in p.text:
                            run.text = case_number
                        # Top party name (20 underscores in row 1)
                        elif run.text == "____________________" and ri == 1:
                            run.text = top_name
                        # Bottom party name (21 underscores in row 4)
                        elif run.text == "_____________________" and ri == 4:
                            run.text = bottom_name
                        # Party labels under each name
                        elif run.text.strip() == "Petitioner" and ri == 2:
                            run.text = run.text.replace("Petitioner", top_role)
                        elif run.text.strip() == "Respondent" and ri == 5:
                            run.text = run.text.replace("Respondent", bottom_role)

    # --- Replace placeholders in body paragraphs ---
    # The body paragraphs between COMES NOW and Respectfully will be fully rewritten,
    # so we only need to handle blanks in the signature/certificate sections here.
    for p in doc.paragraphs:
        # Date blanks — only in certificate/service paragraphs, not signature lines
        if "/s/" not in p.text and "By:" not in p.text and "certify" in p.text.lower():
            replace_in_runs(p, "__________,", f"{datetime.now().strftime('%B %d, %Y')},")
            replace_in_runs(p, "__________", datetime.now().strftime("%B %d, %Y"))

    # Now handle the Count I and Count II content sections.
    # Strategy: find the Count I heading paragraph, remove the template example content
    # after it, and insert our deficiency paragraphs. Same for Count II.

    # Build index of key paragraphs
    count1_idx = None
    count2_idx = None
    wherefore_idx = None

    for i, p in enumerate(doc.paragraphs):
        txt = p.text.strip()
        if txt == "COUNT I":
            count1_idx = i
        elif txt == "COUNT II":
            count2_idx = i
        elif txt.startswith("WHEREFORE,") and our_client in txt:
            wherefore_idx = i

    # We'll clear the example content between COUNT I heading+subheading and COUNT II,
    # and between COUNT II heading+subheading and WHEREFORE,
    # then add our own content.

    # Rather than complex paragraph insertion (which python-docx makes difficult),
    # we'll clear the example paragraphs and rewrite their text in-place.
    # For paragraphs we need to add beyond what the template has, we append at the end
    # and then the document flows naturally.

    # Better approach: clear everything from the first body paragraph after the title
    # through the WHEREFORE section, and rebuild those paragraphs.
    # But that's essentially the "generate from scratch" approach.

    # Simplest correct approach: use the template for caption, signature block, and
    # certificate of service (preserving exact formatting), but rebuild the body
    # content between the title and WHEREFORE.

    # Find the boundaries
    title_idx = None
    comes_now_idx = None
    respectfully_idx = None

    for i, p in enumerate(doc.paragraphs):
        txt = p.text.strip()
        if "OBJECTIONS AND MOTION TO COMPEL" in txt:
            title_idx = i
        if txt.startswith("COMES NOW"):
            comes_now_idx = i
        if txt.startswith("Respectfully"):
            respectfully_idx = i

    if comes_now_idx is None or respectfully_idx is None:
        raise ValueError("Could not find expected template structure")

    # Clear all paragraphs between COMES NOW and Respectfully (exclusive)
    # and rebuild with our content
    body_indices = list(range(comes_now_idx, respectfully_idx))

    # Prepare the body text blocks
    body_blocks = []

    # Introduction
    body_blocks.append((
        f"COMES NOW {our_role}, {our_client}, by and through his/her Attorney, "
        f"{attorney}, {firm_name}, and for his/her Objections and Motion "
        f"to Compel Discovery and for Sanctions against {their_role} states as follows:",
        "Normal", False
    ))
    body_blocks.append(("", "Normal", False))

    # Background
    body_blocks.append((
        f"{their_role} served {doc_title} upon {our_role}.",
        "Normal", False
    ))
    body_blocks.append((
        f"{their_role} provided responses that are deficient, incomplete, evasive, "
        f"or subject to improper objections as described below.",
        "Normal", False
    ))
    body_blocks.append((
        "Mo Court Rule 61.01 (5) (1) authorizes the court to enter an order striking "
        "the pleadings and entering Judgment by Default against a disobedient party. "
        "Further, the Court may in addition to the above sanctions order the disobedient "
        "party to pay reasonable expenses, including attorney's fees.",
        "Normal", False
    ))
    body_blocks.append((
        f"That the discovery requests objected to and/or answered incompletely, along "
        f"with the specific deficiency in each response, are as follows:",
        "Normal", False
    ))

    # Count I: Deficiencies
    if deficiencies:
        body_blocks.append(("COUNT I", "Normal", True))
        body_blocks.append((
            # doc_title is the other side's own title ("Defendant's Answers to ..."),
            # so it is not prefixed with a party possessive again.
            f"{doc_title.upper()}: ANSWERS THAT ARE INCOMPLETE OR NOT ANSWERED",
            "Normal", True
        ))
        body_blocks.append((
            f"{our_role} incorporates by reference all preceding paragraphs.",
            "List Paragraph", False
        ))
        body_blocks.append((
            f"{their_role}'s responses that are incomplete or not answered "
            f"are as follows:",
            "List Paragraph", False
        ))

        for d in deficiencies:
            qnum = d.get("question_number", "?")
            summary = d.get("summary", "")
            completeness = d.get("completeness", "incomplete")
            qtext = d.get("question_text", "")

            if qtext:
                body_blocks.append((
                    f"{q_label(qnum)}: {qtext}",
                    "Normal", False
                ))
            else:
                body_blocks.append((
                    f"{q_label(qnum)}:",
                    "Normal", False
                ))
            body_blocks.append((
                f"{their_role} {'failed to fully respond' if completeness == 'partial' else 'refused to answer' if completeness == 'refused' else 'provided an evasive response'}. {summary}",
                "List Paragraph", False
            ))
            body_blocks.append(("", "List Paragraph", False))

    # Count II: Objections
    if objections:
        body_blocks.append((
            "COUNT II" if deficiencies else "COUNT I",
            "Normal", True
        ))
        body_blocks.append((
            f"{their_role.upper()}'S FAILURE TO FULLY COMPLY OR OBJECTIONS TO "
            f"{our_role.upper()}'S DISCOVERY REQUESTS",
            "Normal", True
        ))
        body_blocks.append((
            f"{our_role} incorporates by reference all preceding paragraphs.",
            "List Paragraph", False
        ))
        body_blocks.append((
            f"{their_role} has failed to wholly answer or made erroneous or improper "
            f"objections to the discovery requests as follows:",
            "List Paragraph", False
        ))

        # One section per objected question: the question, the answer, the objection.
        for o in objections:
            qnum = o.get("question_number", "?")
            grounds = o.get("grounds", "")
            text = o.get("text", "")
            qtext = o.get("question_text", "")
            atext = o.get("answer_text", "")

            body_blocks.append((f"{q_label(qnum)}", "Normal", True))
            if qtext:
                body_blocks.append((f"Question: {qtext}", "List Paragraph", False))
            if atext:
                body_blocks.append((f"Answer: {atext}", "List Paragraph", False))
            body_blocks.append((
                f'{their_role} objected to {q_label(qnum, "Request no.")} by stating "{text}"' if text
                else f'{their_role} objected to Request no. {qnum} on grounds of {grounds}.',
                "List Paragraph", False
            ))
            body_blocks.append((
                "However, this request is reasonably calculated to lead to the discovery "
                "of admissible evidence and is not "
                "unduly burdensome. This objection is improper and should be overruled.",
                "List Paragraph", False
            ))
            body_blocks.append(("", "List Paragraph", False))

    body_blocks.append(("", "Normal", False))

    # WHEREFORE
    body_blocks.append((
        f"WHEREFORE, {our_role} {our_client}, by and through his/her Attorney, "
        f"{attorney}, prays the Court grant the following relief:",
        "Normal", False
    ))
    body_blocks.append(("", "Normal", False))
    body_blocks.append((
        f"Compelling {their_role} to fully and completely answer all discovery "
        f"fully and honestly by a date certain;",
        "Normal", False
    ))
    body_blocks.append((
        f"That {their_role}'s pleadings be stricken and he/she be prevented from "
        f"presenting evidence or that a judgment by default be entered against "
        f"{their_role} for refusal to obey Court Order to Compel;",
        "Normal", False
    ))
    body_blocks.append((
        f"Imposing sanctions as the Court deems appropriate against {their_role} "
        f"for this Motion to Compel and Motion for Sanctions;",
        "Normal", False
    ))
    body_blocks.append((
        f"Enter an order refusing {their_role} to support or oppose claims and "
        f"prohibiting {their_role} from introducing designated matters in evidence;",
        "Normal", False
    ))
    body_blocks.append((
        "For such other and further relief as the Court may determine to be appropriate.",
        "Normal", False
    ))
    body_blocks.append(("", "Normal", False))
    body_blocks.append(("", "Normal", False))

    # Now: overwrite the existing body paragraphs, adding extras as needed
    # First, set the content of existing paragraphs in the body range
    for i, idx in enumerate(body_indices):
        p = doc.paragraphs[idx]
        if i < len(body_blocks):
            text, style_name, bold = body_blocks[i]
            # Clear existing runs
            for run in p.runs:
                run.text = ""
            if p.runs:
                p.runs[0].text = text
                p.runs[0].bold = bold
            else:
                run = p.add_run(text)
                run.bold = bold
                run.font.name = "Times New Roman"
                run.font.size = Pt(12)
            # Try to set style
            try:
                p.style = doc.styles[style_name]
            except KeyError:
                pass
        else:
            # More template paragraphs than we need — clear them
            for run in p.runs:
                run.text = ""

    # If we need more paragraphs than the template had, we need to insert them.
    # python-docx doesn't support easy insertion, so we'll add them after the
    # last body paragraph and before the signature block using XML manipulation.
    if len(body_blocks) > len(body_indices):
        # Find the XML element of the last body paragraph
        last_body_p = doc.paragraphs[body_indices[-1]]
        ref_element = last_body_p._p

        for i in range(len(body_indices), len(body_blocks)):
            text, style_name, bold = body_blocks[i]
            # Create a new paragraph element
            new_p = doc.add_paragraph()
            run = new_p.add_run(text)
            run.bold = bold
            run.font.name = "Times New Roman"
            run.font.size = Pt(12)
            try:
                new_p.style = doc.styles[style_name]
            except KeyError:
                pass

            # Move it: remove from end, insert after ref_element
            body = doc.element.body
            body.remove(new_p._p)
            ref_element.addnext(new_p._p)
            ref_element = new_p._p

    # Signature block and certificate: role and firm identity from firm_settings.
    addr = [l for l in (firm.get("address") or "").split("\n") if l.strip()]
    sig = []
    if firm.get("name"):
        sig.append(("Nolan Law Firm, LLC", firm["name"]))
    if addr:
        sig.append(("210 N Elson St. Ste. A", ", ".join(addr[:-1]) or addr[0]))
        if len(addr) > 1:
            sig.append(("Kirksville, MO 63501", addr[-1]))
    if firm.get("phone"):
        sig.append(("(660) 956-4502", firm["phone"]))
    if firm.get("fax"):
        sig.append(("(660) 956-4145", firm["fax"]))
    if firm.get("email"):
        sig.append(("pnolan@nemolegal.com", firm["email"]))
    if firm.get("barNumber"):
        sig.append(("MO Bar No. 67328", f"MO Bar No. {firm['barNumber']}"))
    sig.append(("Patrick Nolan", attorney))
    for p in doc.paragraphs:
        if "Attorney for Petitioner/Respondent" in p.text:
            replace_in_runs(p, "Petitioner/Respondent", our_role)
        if p.style.name == "p1" or "/s/" in p.text or p.text.strip() == "Patrick Nolan":
            for old, new in sig:
                if old != new:
                    replace_in_runs(p, old, new)

    # Save
    output_path = data["outputPath"]
    doc.save(output_path)
    return output_path


if __name__ == "__main__":
    data = json.load(sys.stdin)
    path = generate_motion(data)
    print(json.dumps({"success": True, "path": path}))
