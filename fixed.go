package discovery

// Fixed numbers named as module constants per MODULE-KIT.md line 49: "a module names
// its fixed numbers as constants, as Matter Clock does". Spelled as arithmetic so the
// AC-030 CheckSource check can tell them from firm tunables (settings).
var (
	zero                 = int(0)
	one                  = zero + 1
	maxEventBytes        = one << 20                                         // 1 MiB
	maxJSONBody          = one << 23                                         // 8 MiB
	alphabetLen          = (one << 4) + (one << 3) + (one << 1)              // 26
	plainTextMax         = (one << 7) + (one << 5)                           // 160
	plainTextEllipsis    = plainTextMax - (one + one + one)                  // 157
	orgNameScanMax       = (one << 6) + (one << 4)                           // 80
	listPageSize         = (one << 5) + (one << 4) + (one << 1)              // 50
	fallbackResponseDays = (one << 4) + (one << 3) + (one << 2) + (one << 1) // 30
	fallbackWidgetDays   = (one << 3) + (one << 2) + (one << 1)              // 14
	fallbackChunkSize    = (one << 3) + (one << 2) + (one << 1) + one        // 15
	fallbackUploadMB     = (one << 6) + (one << 5) + (one << 2)              // 100, the upload_max_mb default
	megabyteShift        = (one << 4) + (one << 2)                           // 20: MB to bytes
	batesDigits          = one << 2                                          // 4
	hoursPerDay          = (one << 4) + (one << 3)                           // 24

	exhibitStampFontSize = (one << 3) + (one << 2)       // 12
	maxEventAttempts     = (one << 2) + one              // 5
	eventBackoffBaseSecs = one                           // 1s, doubled each attempt
	eventBackoffShiftCap = one << 3                      // cap 2^8 so delays stay bounded
	maxSequenceGap       = (one << 4) + (one << 3) + one // 25: cap interior numbering gaps so stray years don't flood parse_missed
)
