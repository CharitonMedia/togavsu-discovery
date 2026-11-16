#!/usr/bin/env python3
"""Regenerates the six Stage 7 fixture .docx files. All content is fictitious.
Run: python3 build_fixtures.py   (writes next to this script, then self-checks)"""
import os, re
from docx import Document
from docx.shared import Pt, Inches
from docx.enum.text import WD_ALIGN_PARAGRAPH

HERE = os.path.dirname(os.path.abspath(__file__))
C = WD_ALIGN_PARAGRAPH.CENTER

SERVER_SIG = ["Respectfully submitted,", "EXAMPLE LAW OFFICE, LLC", "",
              "/s/ Pat Example", "Pat Example, Mo. Bar No. 00000",
              "4321 Example Avenue, Suite 100", "Springfield, MO 65800",
              "Telephone: (417) 555-0100", "pat.example@example.com"]


def p(doc, text="", bold=False, align=None, indent=None):
    para = doc.add_paragraph()
    r = para.add_run(text)
    r.bold = bold
    if align is not None:
        para.alignment = align
    if indent:
        para.paragraph_format.left_indent = Inches(indent)
    return para


def build(fname, court, plaintiff, plabel, defendant, dlabel, case_no, title,
          prelim, instructions, definitions, sections, served_on_for,
          date_line, verification=None, general_objections=None, dr=False):
    doc = Document()
    st = doc.styles["Normal"]
    st.font.name = "Times New Roman"
    st.font.size = Pt(12)
    for line in court:
        p(doc, line, bold=True, align=C)
    p(doc)
    if dr:
        p(doc, "IN RE THE MARRIAGE OF:")
    p(doc, plaintiff + ",")
    p(doc, plabel + ",", indent=1.0)
    p(doc, ("and" if dr else "v.") + "\t\t\t\t\tCase No. " + case_no)
    p(doc, defendant + ",")
    p(doc, dlabel + ".", indent=1.0)
    p(doc)
    p(doc, title, bold=True, align=C)
    p(doc)
    for t in prelim:
        p(doc, t)
    if general_objections:
        p(doc, "GENERAL OBJECTIONS", bold=True, align=C)
        for i, t in enumerate(general_objections, 1):
            p(doc, f"{i}. {t}")
    if instructions:
        p(doc, "INSTRUCTIONS", bold=True, align=C)
        for i, t in enumerate(instructions, 1):
            p(doc, f"{i}. {t}")
    if definitions:
        p(doc, "DEFINITIONS", bold=True, align=C)
        for i, t in enumerate(definitions):
            p(doc, f"{chr(65 + i)}. {t}")
    for heading, label, items, alabel in sections:
        p(doc, heading, bold=True, align=C)
        for n, item in enumerate(items, 1):
            q = item[0] if isinstance(item, tuple) else item
            lines = q.split("\n")
            para = doc.add_paragraph()
            para.add_run(f"{label} NO. {n}: ").bold = True
            para.add_run(lines[0])
            for sub in lines[1:]:
                p(doc, sub, indent=0.5)
            if isinstance(item, tuple):
                para = doc.add_paragraph()
                para.add_run(f"{alabel}: ").bold = True
                if item[1]:
                    para.add_run(item[1].split("\n")[0])
                    for extra in item[1].split("\n")[1:]:
                        p(doc, extra)
            p(doc)
    for line in SERVER_SIG:
        p(doc, line)
    p(doc, served_on_for[0])
    if verification:
        p(doc)
        p(doc, "VERIFICATION", bold=True, align=C)
        for t in verification:
            p(doc, t)
    p(doc)
    p(doc, "CERTIFICATE OF SERVICE", bold=True, align=C)
    p(doc, f"The undersigned certifies that on {date_line}, a true and correct copy of the "
           "foregoing was served by electronic mail upon: Casey Placeholder, Placeholder "
           "Legal, LLC, 100 Sample Plaza, Springfield, MO 65800, "
           f"casey.placeholder@example.com, {served_on_for[1]}.")
    p(doc, "/s/ Pat Example")
    doc.save(os.path.join(HERE, fname))


# ---------------------------------------------------------------- served-1
CIV_INSTR = [
    "These Interrogatories are served pursuant to Missouri Supreme Court Rules 56.01 and 57.01. "
    "Each Interrogatory must be answered separately and fully in writing under oath within thirty (30) days after service.",
    "Answers shall include all information available to You, including information in the possession of Your officers, "
    "employees, agents, and attorneys.",
    "If You cannot answer any Interrogatory in full after exercising due diligence, answer to the extent possible, "
    "state the reason You cannot answer the remainder, and state whatever information You have concerning the unanswered portion.",
    "If You object to any Interrogatory or part of an Interrogatory, state the specific grounds for the objection and "
    "answer any part of the Interrogatory to which You do not object.",
    "If You withhold any information on a claim of privilege, identify the nature of the privilege claimed and describe "
    "the information withheld in a manner sufficient to permit the Court to assess the claim.",
    "Unless otherwise stated, the relevant time period for these Interrogatories is January 1, 2024, to the present.",
    "These Interrogatories are continuing in nature. You must timely supplement Your answers as required by Rule 56.01(e).",
]
CIV_DEFS = [
    '"You," "Your," and "Defendant" mean Defendant Northfield Sample Logistics, Inc., and its officers, directors, '
    "employees, agents, representatives, and all other persons acting or purporting to act on its behalf.",
    '"Plaintiff" means Plaintiff Brightwater Example Fabrication, LLC.',
    '"Supply Agreement" means the Supply Agreement between Plaintiff and Defendant dated March 3, 2025, attached to the Petition as Exhibit A.',
    '"Identify," when used with respect to a natural person, means to state the person\'s full name, last known residential '
    "and business address, telephone number, and relationship to You (for example, employee, customer, or family member). "
    '"Identify," when used with respect to an entity, means to state its full name and the address of its principal place of business.',
    '"Document" has the broadest meaning permitted by Rule 58.01 and includes any written, printed, typed, recorded, graphic, '
    "or electronically stored information of any kind, including emails, text messages, spreadsheets, and drafts, "
    "in Your possession, custody, or control.",
    '"Communication" means any transmission of information by any means, whether oral, written, or electronic.',
    '"Person" means any natural person, corporation, partnership, limited liability company, association, or governmental entity.',
]
S1_ROGS = [
    "Identify each person answering or assisting in answering these Interrogatories, and state the job title of each.",
    "State whether You contend that Plaintiff breached the Supply Agreement and, if so:\n"
    "(a) identify each provision of the Supply Agreement You contend Plaintiff breached;\n"
    "(b) state the date of each alleged breach;\n"
    "(c) identify each person with knowledge of each alleged breach; and\n"
    "(d) identify every Document that supports Your contention.",
    "Identify every business entity in which Defendant's President, Dale Sample, has held any ownership interest since his birth.",
    "Describe in detail all Communications between You and Your attorneys concerning the Supply Agreement or this lawsuit, "
    "including the substance of any legal advice You received.",
    'Describe in detail every "material irregularity" in Your performance under the Supply Agreement.',
    "For each shipment of goods You rejected under the Supply Agreement:\n"
    "(a) state the date of the shipment;\n"
    "(b) state the quantity and part numbers of the goods rejected;\n"
    "(c) state each reason for the rejection; and\n"
    "(d) identify the person who made the decision to reject the shipment.",
    "Identify each category of damages You claim in Your Counterclaim, and for each category state the amount claimed "
    "and the method by which You calculated that amount.",
    "Identify each person You expect to call as an expert witness at trial and, for each, state the expert's qualifications, "
    "the subject matter on which the expert is expected to testify, and the expert's opinions, as provided in Rule 56.01(b)(4).",
    "Explain why You intentionally withheld payment of Plaintiff's Invoice No. 4471 after You acknowledged that the goods "
    "covered by that invoice were conforming.",
    "Identify every insurance agreement under which any insurer may be liable to satisfy all or part of any judgment "
    "entered in this action, and state the policy limits of each.",
]
build("served-1-rogs-only.docx", ["IN THE CIRCUIT COURT OF EXAMPLE COUNTY, MISSOURI"],
      "BRIGHTWATER EXAMPLE FABRICATION, LLC", "Plaintiff",
      "NORTHFIELD SAMPLE LOGISTICS, INC.", "Defendant", "26EX-CV00001",
      "PLAINTIFF'S FIRST SET OF INTERROGATORIES DIRECTED TO DEFENDANT",
      ["COMES NOW Plaintiff Brightwater Example Fabrication, LLC, by and through its undersigned counsel, and pursuant to "
       "Missouri Supreme Court Rule 57.01 propounds the following First Set of Interrogatories upon Defendant Northfield "
       "Sample Logistics, Inc., to be answered separately, fully, in writing, and under oath within thirty (30) days of service."],
      CIV_INSTR, CIV_DEFS, [("INTERROGATORIES", "INTERROGATORY", S1_ROGS, None)],
      ("Attorney for Plaintiff", "Attorney for Defendant"), "October 1, 2026")

# ---------------------------------------------------------------- served-2
DR_INSTR = [
    "These Requests are served pursuant to Missouri Supreme Court Rules 56.01 and 58.01. You are requested to produce the "
    "documents described below at the offices of Example Law Office, LLC, 4321 Example Avenue, Suite 100, Springfield, "
    "MO 65800, within thirty (30) days after service.",
    "Produce all responsive documents in Your possession, custody, or control, including documents held by Your agents, "
    "accountants, financial institutions, or attorneys from whom You have the right to obtain them.",
    "Organize and label the documents to correspond with the numbered Request to which they respond, or produce them as "
    "they are kept in the usual course of business.",
    "If You withhold any document on a claim of privilege, provide a privilege log stating the date, author, recipients, "
    "general subject matter, and privilege claimed for each document withheld.",
    "If any responsive document has been lost or destroyed, identify the document and state the circumstances of its loss or destruction.",
    "Electronically stored information shall be produced in its native format or in reasonably usable searchable PDF.",
    "These Requests are continuing. Supplement Your production as required by Rule 56.01(e).",
]
DR_DEFS = [
    '"You," "Your," and "Respondent" mean Respondent Riley B. Example and any person acting on Respondent\'s behalf.',
    '"Petitioner" means Petitioner Jordan A. Example.',
    '"Marriage" means the marriage of Petitioner and Respondent, solemnized on June 18, 2016.',
    '"Document" has the broadest meaning permitted by Rule 58.01 and includes writings, records, statements, photographs, '
    "emails, text messages, social media content, and electronically stored information of every kind.",
    '"Financial account" means any checking, savings, money market, certificate of deposit, brokerage, investment, '
    "cryptocurrency, or other account at any bank, credit union, brokerage, or other financial institution.",
    '"Relating to" means concerning, referring to, describing, evidencing, or constituting.',
]
S2_RFPS = [
    "Your federal and state income tax returns for tax years 2022, 2023, 2024, and 2025, including all schedules, "
    "attachments, W-2 forms, and 1099 forms.",
    "All statements for every Financial account held in Your name, individually or jointly with any other person, "
    "from January 1, 2023, to the present.",
    "All text messages You have ever sent or received, from any device, to or from any person.",
    "All Documents relating to Your high school academic records, class rankings, and extracurricular activities.",
    "All pay stubs, earnings statements, and other records of compensation You received from any employer from "
    "January 1, 2025, to the present.",
    "All statements for any account at any bank, credit union, or other financial institution in which You have held "
    "any interest at any time since January 1, 2023.",
    "All statements from January 1, 2023, to the present for any 401(k), IRA, pension, or other retirement account in which You have an interest.",
    "All Documents reflecting Communications between You and Your attorney regarding the division of marital property in this action.",
]
build("served-2-rfp-only.docx",
      ["IN THE CIRCUIT COURT OF SAMPLE COUNTY, MISSOURI", "FAMILY COURT DIVISION"],
      "JORDAN A. EXAMPLE", "Petitioner", "RILEY B. EXAMPLE", "Respondent", "26SA-DR00002",
      "PETITIONER'S FIRST REQUEST FOR PRODUCTION OF DOCUMENTS DIRECTED TO RESPONDENT",
      ["COMES NOW Petitioner Jordan A. Example, by and through counsel, and pursuant to Missouri Supreme Court Rule 58.01 "
       "requests that Respondent Riley B. Example produce the following documents for inspection and copying within thirty (30) days of service."],
      DR_INSTR, DR_DEFS, [("REQUESTS FOR PRODUCTION", "REQUEST FOR PRODUCTION", S2_RFPS, None)],
      ("Attorney for Petitioner", "Attorney for Respondent"), "October 5, 2026", dr=True)

# ---------------------------------------------------------------- served-3
PI_INSTR = [
    "These Interrogatories and Requests for Production are served pursuant to Missouri Supreme Court Rules 56.01, 57.01, "
    "and 58.01. Answer each Interrogatory separately and fully in writing under oath, and produce the requested documents, "
    "within thirty (30) days after service.",
    "If You object to any Interrogatory or Request, state the specific grounds and respond to any portion to which You do not object.",
    "If You withhold any information or document on a claim of privilege, describe the nature of what is withheld in a "
    "manner sufficient to enable the Court to assess the claim.",
    "These Interrogatories and Requests are continuing. Supplement Your answers and production as required by Rule 56.01(e).",
]
PI_DEFS = [
    '"You," "Your," and "Defendant" mean Defendant Avery L. Placeholder.',
    '"Plaintiff" means Plaintiff Morgan T. Sample.',
    '"Collision" means the motor vehicle collision at the intersection of Example Road and Sample Highway in Mockton County, '
    "Missouri, on or about February 9, 2026, described in the Petition.",
    '"Your vehicle" means the 2019 Example Motors sedan You were operating at the time of the Collision.',
    '"Identify," when used with respect to a natural person, means to state the person\'s full name, last known address, '
    "telephone number, and relationship to You.",
    '"Document" has the broadest meaning permitted by Rule 58.01.',
]
S3_ROGS = [
    "State Your full name, any other names You have used, Your date of birth, and Your driver's license number and issuing state.",
    "State every address at which You have resided during the past five (5) years, and the dates You resided at each address.",
    "Describe in detail how the Collision occurred, including Your direction of travel, Your speed, the lane You occupied, "
    "and the actions You took immediately before impact.",
    "State whether You contend that Missouri's comparative fault doctrine bars or reduces Plaintiff's recovery, and set forth "
    "each legal authority and legal theory upon which You rely for the conclusion that Plaintiff was negligent per se.",
    "State whether You were using a mobile telephone at the time of the Collision and, if so, identify the wireless carrier "
    "and the telephone number of that device.",
    "Identify each person who witnessed the Collision or who arrived at the scene within thirty (30) minutes after the Collision.",
    "Identify all alcoholic beverages, medications, and drugs You consumed in the twenty-four (24) hours before the Collision, "
    "including the amount and time of each.",
]
S3_RFPS = [
    "All photographs, video recordings, and diagrams of the scene of the Collision, the vehicles involved, or any party, "
    "taken at any time after the Collision.",
    "The declarations page of every automobile liability insurance policy that was in effect at the time of the Collision and covering You or Your vehicle.",
    "Your mobile telephone records showing calls, texts, and data usage for the period one (1) hour before through one (1) hour after the Collision.",
    "All Documents identified in, or relied upon in preparing, Your answers to the foregoing Interrogatories.",
    "Any and all Documents that relate in any way to Your vehicle, from the date of its manufacture to the present.",
]
build("served-3-mixed.docx", ["IN THE CIRCUIT COURT OF MOCKTON COUNTY, MISSOURI"],
      "MORGAN T. SAMPLE", "Plaintiff", "AVERY L. PLACEHOLDER", "Defendant", "26MK-CV00003",
      "PLAINTIFF'S FIRST INTERROGATORIES AND REQUESTS FOR PRODUCTION DIRECTED TO DEFENDANT",
      ["COMES NOW Plaintiff Morgan T. Sample, by and through counsel, and pursuant to Missouri Supreme Court Rules 57.01 and "
       "58.01 serves the following Interrogatories and Requests for Production upon Defendant Avery L. Placeholder."],
      PI_INSTR, PI_DEFS,
      [("I. INTERROGATORIES", "INTERROGATORY", S3_ROGS, None),
       ("II. REQUESTS FOR PRODUCTION", "REQUEST FOR PRODUCTION", S3_RFPS, None)],
      ("Attorney for Plaintiff", "Attorney for Defendant"), "October 8, 2026")

# ---------------------------------------------------------------- answers-1
A1 = [
    ("Identify each person answering or assisting in answering these Interrogatories, and state the job title of each.",
     "Lena Placeholder, Vice President of Operations, Quarry Sample Materials, Inc., 900 Example Industrial Parkway, "
     "Springfield, MO 65800, (417) 555-0142, lena.placeholder@example.com. Ms. Placeholder was assisted by Marcus Example, "
     "Controller, at the same business address, (417) 555-0143."),
    ("Identify each person with knowledge of the facts alleged in the Petition, and for each person state the subject of his or her knowledge.",
     "Lena Placeholder (identified above): the Delivery Agreement, scheduling, and Plaintiff's complaints. "
     "Tom Sampleton, Defendant's former dispatch supervisor, last known address 45 Fictional Court, Springfield, MO 65801: "
     "dispatch of loads to Plaintiff's sites. Dwayne Mockley, delivery driver, (417) 555-0158: delivery of aggregate to Plaintiff. "
     "Rita Demo, Plaintiff's project manager. Defendant will supplement this answer with the names of its other drivers."),
    ("State the date on which Defendant made its first delivery of aggregate to Plaintiff under the Delivery Agreement, and the location of that delivery.",
     "Defendant's first delivery under the Delivery Agreement was made on April 14, 2025, to Plaintiff's Example Ridge job site."),
    ("State the total amount Plaintiff has paid Defendant under the Delivery Agreement.",
     "Plaintiff has paid Defendant a total of $84,500.00 under the Delivery Agreement."),
    ("Identify all other customers to whom Defendant delivered aggregate from Quarry Lot 7 during 2025.",
     "Defendant objects to this Interrogatory as overly broad, unduly burdensome, and seeking confidential commercial "
     "information not reasonably calculated to lead to the discovery of admissible evidence."),
    ("Describe each complaint Defendant received from Plaintiff regarding the quality of the aggregate delivered, including "
     "the date of the complaint, the person who made it, and the person who received it.",
     "Plaintiff's site superintendent, Gary Fakename, telephoned Lena Placeholder on or about May 2, 2025, after the first "
     "delivery on April 21, 2025, to complain about gradation. Defendant received no written complaint until a letter from "
     "Plaintiff's counsel dated June 10, 2025."),
    ("State the factual basis for Defendant's Counterclaim for unpaid invoices, and identify each unpaid invoice by number, date, and amount.",
     "Plaintiff paid only $48,500.00 of the $112,000.00 contract price, leaving a balance of $63,500.00 that remains unpaid "
     "despite Defendant's demands."),
    ("Identify each person or entity that tested or inspected the aggregate Defendant delivered to Plaintiff, and state the results of each test or inspection.",
     "Gradation testing was performed by Example Geotech Labs, LLC, 300 Sample Road, Columbia, MO 65200, (573) 555-0177, "
     "through its technician Priya Testcase, priya.testcase@example.com. The first load, delivered to Plaintiff's "
     "Mockingbird Flats yard, passed gradation testing."),
    ("Describe all Communications between Defendant and Plaintiff regarding any change to the delivery schedule, including "
     "the date, participants, and substance of each Communication.",
     "Defendant objects to this Interrogatory as vague. Subject to and without waiving this objection, see documents produced."),
    ("Identify each person Defendant expects to call as a witness at the trial of this matter.", ""),
]
build("answers-1.docx", ["IN THE CIRCUIT COURT OF EXAMPLE COUNTY, MISSOURI"],
      "CEDAR EXAMPLE BUILDERS, LLC", "Plaintiff", "QUARRY SAMPLE MATERIALS, INC.", "Defendant", "26EX-CV00011",
      "DEFENDANT'S ANSWERS TO PLAINTIFF'S FIRST SET OF INTERROGATORIES",
      ["COMES NOW Defendant Quarry Sample Materials, Inc., by and through counsel, and pursuant to Missouri Supreme Court Rule "
       "57.01 states the following Answers to Plaintiff's First Set of Interrogatories. Capitalized terms (including "
       "\"Delivery Agreement,\" meaning the Aggregate Delivery Agreement between the parties dated March 20, 2025, and "
       "\"Communications\") have the meanings given in Plaintiff's Definitions."],
      None, None, [("ANSWERS TO INTERROGATORIES", "INTERROGATORY", A1, "ANSWER")],
      ("Attorney for Defendant", "Attorney for Plaintiff"), "October 12, 2026",
      verification=["STATE OF MISSOURI )", ")ss.", "COUNTY OF EXAMPLE )",
                    "Lena Placeholder, being first duly sworn, states that she is the Vice President of Operations of "
                    "Defendant Quarry Sample Materials, Inc., that she is authorized to make this verification on its behalf, "
                    "and that the foregoing Answers are true and correct according to her best knowledge, information, and belief.",
                    "/s/ Lena Placeholder",
                    "Subscribed and sworn to before me on October 12, 2026.", "/s/ Notary Public (fictitious)"])

# ---------------------------------------------------------------- answers-2
A2_RFP = [
    ("Your federal and state income tax returns for tax years 2022 through 2025, including all schedules and attachments.",
     "Subject to and without waiving the General Objections, Respondent will produce his 2023 and 2024 returns. "
     "Respondent's 2022 return is in the possession of the parties' former accountant, Dana Ledgerly, CPA, of Ledgerly "
     "Sample Tax Service, 77 Example Avenue, Springfield, MO 65804, (417) 555-0131."),
    ("All statements from January 1, 2023, to the present for every financial account held in Your name, individually or jointly.",
     "Subject to and without waiving the General Objections, Respondent will produce statements for the accounts "
     "identified in his Answer to Interrogatory No. 2."),
    ("All pay stubs and earnings statements from January 1, 2025, to the present.",
     "Respondent will produce the requested pay stubs."),
    ("All statements from January 1, 2023, to the present for any 401(k), IRA, pension, or other retirement account in which You have an interest.",
     "Subject to and without waiving the General Objections, Respondent will produce the most recent quarterly statement "
     "for his 401(k) account through Example Manufacturing Co."),
    ("All Communications between You and any third party regarding the parties' marital finances from January 1, 2023, to the present.",
     "Objection. These documents are protected by the attorney-client privilege and the work product doctrine."),
    ("All Documents relating to any motor vehicle titled to either party.",
     "Respondent will produce the certificate of title and the most recent loan statement for the 2021 Example Motors pickup "
     "titled to Respondent, which is the only vehicle titled to either party."),
    ("All credit card statements for any account on which You are an authorized user, from January 1, 2023, to the present.", ""),
    ("All Documents supporting Your contention that the residence at 1234 Example Lane, Springfield, MO 65800, is Your separate property.",
     "Subject to and without waiving the General Objections, Respondent will produce the deed and closing statement from his "
     "2016 purchase of the residence, together with the gift letter from his mother, Margaret Exampel, for the $40,000.00 "
     "down payment."),
]
A2_ROG = [
    ("Identify each employer You have had since January 1, 2020, and for each state the employer's address, Your dates of "
     "employment, Your position, and Your gross income from that employer for each calendar year.",
     "Example Manufacturing Co., 500 Placeholder Boulevard, Springfield, MO 65802, from 2014 to present, Shift Supervisor. "
     "Respondent's 2025 gross income was approximately $72,000."),
    ("Identify every financial account in which You have held an interest since January 1, 2023, stating the institution, "
     "account type, last four digits of the account number, and current balance.",
     "Joint checking account at Example Community Bank, ending 0000, approximate balance $3,200. Individual savings account at "
     "Sample Credit Union, ending 1111, approximate balance $9,800."),
    ("State the factual basis for Your contention that the residence at 1234 Example Lane, Springfield, MO 65800, is Your "
     "nonmarital property, including the source of all funds used for its purchase and for each mortgage payment.",
     "I purchased the home in 2016 before the marriage. The down payment of $25,000.00 was a gift from my aunt, Margaret "
     "Example. I have paid the mortgage from my own wages."),
    ("Identify each person You expect to call as a witness at trial and summarize the testimony You expect each to give.",
     "Respondent's sister, Jamie Example-Doe, (417) 555-0164, jamie.exampledoe@example.com; Respondent's neighbor, Pat "
     "Neighborly, 1236 Example Lane, Springfield, MO 65800; and Respondent's supervisor, Chris Bossman, Example Manufacturing "
     "Co. Their testimony will relate to the marriage generally."),
]
build("answers-2.docx",
      ["IN THE CIRCUIT COURT OF SAMPLE COUNTY, MISSOURI", "FAMILY COURT DIVISION"],
      "TAYLOR M. EXAMPLE", "Petitioner", "CASEY R. EXAMPLE", "Respondent", "26SA-DR00012",
      "RESPONDENT'S RESPONSES TO PETITIONER'S FIRST REQUESTS FOR PRODUCTION AND ANSWERS TO PETITIONER'S FIRST INTERROGATORIES",
      ["COMES NOW Respondent Casey R. Example, by and through counsel, and pursuant to Missouri Supreme Court Rules 57.01 "
       "and 58.01 states the following Responses and Answers. Respondent's General Objections are incorporated into each "
       "Response and Answer below as though fully set forth therein."],
      None, None,
      [("RESPONSES TO REQUESTS FOR PRODUCTION", "REQUEST FOR PRODUCTION", A2_RFP, "RESPONSE"),
       ("ANSWERS TO INTERROGATORIES", "INTERROGATORY", A2_ROG, "ANSWER")],
      ("Attorney for Respondent", "Attorney for Petitioner"), "October 15, 2026",
      general_objections=[
          "Respondent objects to each Request and Interrogatory to the extent it is overly broad, unduly burdensome, "
          "vague, ambiguous, or seeks information not relevant to any party's claim or defense.",
          "Respondent objects to each Request and Interrogatory to the extent it seeks information protected by the "
          "attorney-client privilege, the work product doctrine, or any other applicable privilege.",
          "Respondent objects to Petitioner's Definitions and Instructions to the extent they impose obligations beyond "
          "those required by the Missouri Supreme Court Rules.",
          "Respondent reserves the right to supplement or amend these Responses and Answers.",
      ],
      verification=["STATE OF MISSOURI )", ")ss.", "COUNTY OF SAMPLE )",
                    "Casey R. Example, being first duly sworn, states that he has read the foregoing Answers to "
                    "Interrogatories and that they are true and correct according to his best knowledge and belief.",
                    "/s/ Casey R. Example",
                    "Subscribed and sworn to before me on October 15, 2026.", "/s/ Notary Public (fictitious)"],
      dr=True)

# ---------------------------------------------------------------- answers-3
A3 = [
    ("State Your full name, any other names You have used, Your date of birth, Your current address, and the last four digits of Your Social Security number.",
     "Jesse Kai Sample; no other names; date of birth January 1, 1980; 1234 Example Lane, Springfield, MO 65800; last four digits 0000."),
    ("Describe how the Incident occurred, including the date, time, and location.",
     "On September 14, 2025, at about 4:30 p.m., I was stopped at the red light at Example Avenue and Sample Street in "
     "Springfield, Missouri, when Defendant's tractor-trailer struck the rear of my car."),
    ("Describe each injury You claim to have sustained as a result of the Incident.",
     "Injuries to my neck, upper back, and left shoulder, and recurring headaches."),
    ("Identify each health care provider who has examined or treated You for any injury You attribute to the Incident, "
     "stating each provider's name, address, and the dates of treatment.",
     "(1) Sample Regional Medical Center, Emergency Department, 100 Hospital Drive, Springfield, MO 65800, (417) 555-0101, "
     "on the date of the Incident.\n"
     "(2) Dr. Alex Spineworth, D.C., Example Chiropractic Clinic, 22 Sample Plaza, Springfield, MO 65801, (417) 555-0118, "
     "September 2025 through January 2026.\n"
     "(3) Dr. Morgan Ortho, M.D., Placeholder Orthopedic Associates, 4500 Example Parkway, Suite 200, Springfield, MO 65804, "
     "(417) 555-0125, November 2025 to the present.\n"
     "(4) Sam Stretchley, P.T., Riverbend Sample Physical Therapy, 8 Mock Street, Springfield, MO 65802, December 2025 through March 2026."),
    ("State whether You were transported from the scene of the Incident and, if so, by whom and to what facility.",
     "Yes. Mid-State Example Ambulance District transported me from the scene on September 12, 2025, to Sample Regional "
     "Medical Center."),
    ("Identify every injury to Your neck, back, or shoulders that You sustained before the Incident, stating for each the "
     "date, how it occurred, and each provider who treated it.",
     "I have had only one prior injury to my neck, back, or shoulders: a back strain in 2019 from lifting at work, treated by "
     "my family doctor, Dr. Robin Familia, Example Family Medicine, 300 Sample Road, Springfield, MO 65803. It fully resolved."),
    ("State whether You were using a mobile telephone or other electronic device at any time during the five (5) minutes "
     "before the Incident and, if so, describe that use.",
     "I was wearing my seat belt at the time of the Incident, and my airbag deployed."),
    ("State the name and address of each employer You claim lost wages from, Your rate of pay, the dates You missed work, "
     "and the total amount of lost wages You claim.",
     "Sample Grocery Co-op, 9 Example Street, Springfield, MO 65800. I missed about six weeks of work. I will supplement this "
     "answer with the total amount."),
    ("State whether You have ever made any claim or filed any lawsuit for personal injury, workers' compensation, or "
     "disability benefits, before or after the Incident, and for each identify the date, the nature of the claim, and its outcome.",
     "I have never filed a lawsuit against anyone for personal injury. Any insurance matters were handled by my insurance company."),
    ("Describe Your general physical condition during the five (5) years before the Incident.",
     "Other than my two earlier injuries, the 2019 back strain and a 2022 neck strain from a fall at home, I was in good "
     "health and had no physical limitations."),
    ("Identify each person who witnessed the Incident or who has knowledge of how it occurred.",
     "Deputy D. Badgely, Mockton County Sheriff's Office, Report No. 25-00000; my cousin Lee Samplecousin, who was a "
     "passenger in my car, (417) 555-0193, lee.samplecousin@example.com; and an unidentified man at the gas station on the "
     "corner who told me he saw the whole thing."),
    ("Identify each person You expect to call as an expert witness at trial, and state the subject matter and substance of "
     "each expert's expected testimony.",
     "Plaintiff objects to this Interrogatory as premature. Plaintiff will disclose experts in accordance with the Court's scheduling order."),
]
build("answers-3.docx", ["IN THE CIRCUIT COURT OF MOCKTON COUNTY, MISSOURI"],
      "JESSE K. SAMPLE", "Plaintiff", "FICTIONAL FREIGHT LINES, INC.", "Defendant", "26MK-CV00013",
      "PLAINTIFF'S ANSWERS TO DEFENDANT'S FIRST INTERROGATORIES",
      ["COMES NOW Plaintiff Jesse K. Sample, by and through counsel, and pursuant to Missouri Supreme Court Rule 57.01 states "
       "the following Answers to Defendant's First Interrogatories. \"Incident\" has the meaning given in Defendant's "
       "Definitions: the motor vehicle collision alleged in the Petition."],
      None, None, [("ANSWERS TO INTERROGATORIES", "INTERROGATORY", A3, "ANSWER")],
      ("Attorney for Plaintiff", "Attorney for Defendant"), "October 19, 2026",
      verification=["STATE OF MISSOURI )", ")ss.", "COUNTY OF MOCKTON )",
                    "Jesse K. Sample, being first duly sworn, states that the foregoing Answers are true and correct "
                    "according to Plaintiff's best knowledge, information, and belief.",
                    "/s/ Jesse K. Sample",
                    "Subscribed and sworn to before me on October 19, 2026.", "/s/ Notary Public (fictitious)"])


# ---------------------------------------------------------------- self-check
EXPECT = {
    "served-1-rogs-only.docx": {"INTERROGATORY": 10},
    "served-2-rfp-only.docx": {"REQUEST FOR PRODUCTION": 8},
    "served-3-mixed.docx": {"INTERROGATORY": 7, "REQUEST FOR PRODUCTION": 5},
    "answers-1.docx": {"INTERROGATORY": 10},
    "answers-2.docx": {"REQUEST FOR PRODUCTION": 8, "INTERROGATORY": 4},
    "answers-3.docx": {"INTERROGATORY": 12},
}
for f, want in EXPECT.items():
    text = "\n".join(x.text for x in Document(os.path.join(HERE, f)).paragraphs)
    for label, n in want.items():
        got = [int(m) for m in re.findall(rf"^{label} NO\. (\d+):", text, re.M)]
        assert got == list(range(1, n + 1)), (f, label, got)
    for bad in re.findall(r"\(\d{3}\) 555-(\d{4})", text):
        assert 100 <= int(bad) <= 199, (f, bad)
    for email in re.findall(r"[\w.]+@([\w.]*\w)", text):
        assert email == "example.com", (f, email)
    assert "CERTIFICATE OF SERVICE" in text and "Pat Example, Mo. Bar No. 00000" in text, f
    print("OK", f, want)
