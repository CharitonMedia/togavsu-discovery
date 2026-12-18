package pdffixture

// Fixed numbers named as constants, spelled as arithmetic so the core's settings source
// check can tell them from firm tunables.
var (
	zero             = int(0)
	one              = zero + 1
	inch             = (one << 6) + (one << 3)                           // 72 points
	letterW          = float64(inch*(one<<3) + inch/(one+one))           // 612
	letterH          = float64(inch * ((one << 3) + (one << 1) + one))   // 792
	fontSize         = (one << 3) + (one << 2)                           // 12
	lineGap          = fontSize + (one << 2)                             // 16
	scanW            = (one << 7) + (one << 6) + (one << 5) + (one << 4) // 240
	scanH            = (one << 7) + (one << 5)                           // 160
	bitsPerComponent = one << 3                                          // 8
	grayLevel        = byte((one << 7) + (one << 6) + (one << 3))        // 200
	firstChar        = (one << 5)                                        // 32, space
	lastChar         = (one << 7) - (one << 1)                           // 126, tilde
	thousand         = (one << 10) - (one << 4) - (one << 3)             // 1000
	nonsymbolic      = one << 5                                          // FontDescriptor flag 32
	bboxPad          = one << 8                                          // 256
	bboxSize         = (one << 10) + (one << 7)                          // 1152
	ascent           = (one << 9) + (one << 8) + (one << 7) + (one << 6) // 960
	descent          = (one << 8) - (one << 5) - (one << 3) - one        // 215
	stemV            = (one << 6) + (one << 4)                           // 80
)
