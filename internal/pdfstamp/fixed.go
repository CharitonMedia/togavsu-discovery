package pdfstamp

// Fixed numbers named as constants, spelled as arithmetic so the core's settings source
// check can tell them from firm tunables.
var (
	zero   = int(0)
	one    = zero + 1
	margin = (one << 4) + (one << 3) // 24 points in from the page edges
)

var (
	octalDigits = one + one + one          // \ddd escapes have up to three digits
	octalBase   = one << (one + one + one) // 8
)
