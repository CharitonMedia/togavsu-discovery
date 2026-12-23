package discovery

import "strings"

// plainResponseDOCX is Discovery's plain layout for a response when the firm hasn't
// loaded a responses template: the caption in the firm's layout, a heading, each request
// with its answer, the signature block from the firm block, and a certificate of service
// heading with a line for the attorney to complete in the working copy. It is
// formatting only; every word of law in it comes from the firm's answers and objections.
func plainResponseDOCX(c caption, vals map[string]string, body, exhibit []string) []byte {
	var b strings.Builder
	b.WriteString(c.XML())
	b.WriteString(docxParaRun(docxRun(vals["role"]+"'s "+vals["heading"]+" to "+vals["title"], true), "center"))
	b.WriteString(docxPara("", ""))
	for _, l := range body {
		b.WriteString(docxPara(l, ""))
	}
	b.WriteString(docxPara("", ""))
	b.WriteString(docxPara("_________________________________", ""))
	for _, l := range strings.Split(vals["signature_block"], "\n") {
		if strings.TrimSpace(l) != "" {
			b.WriteString(docxPara(l, ""))
		}
	}
	b.WriteString(docxPara(vals["signature"], ""))
	b.WriteString(docxPara("", ""))
	b.WriteString(docxParaRun(docxRun("CERTIFICATE OF SERVICE", true), "center"))
	b.WriteString(docxPara("[Add how, when and on whom this was served.]", ""))
	b.WriteString(docxPara("", ""))
	b.WriteString(docxPara("_________________________________", ""))
	for _, l := range exhibit {
		b.WriteString(docxPara(l, ""))
	}
	return packDocument(b.String())
}
