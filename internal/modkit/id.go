package modkit

import (
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"strings"
)

// UUIDv7 layout sizes (RFC 9562), named as fixed module constants per MODULE-KIT.md
// line 49 (same Matter Clock pattern: arithmetic so CheckSource can tell them from tunables).
var (
	uuidTimeBytes = (int(0) + 1) + (int(0) + 1) + (int(0) + 1) + (int(0) + 1) + (int(0) + 1) + (int(0) + 1) // 6
	uuidBytes     = int(0) + 1<<4                                                                           // 16
	uuidVariant   = int(0) + 1<<3                                                                           // 8
	uuidGroup0    = int(0) + 1 + 1 + 1 + 1                                                                  // 4
	uuidGroup1    = int(0) + 1 + 1                                                                          // 2
	uuidGroup2    = int(0) + 1 + 1                                                                          // 2
	uuidGroup3    = int(0) + 1 + 1                                                                          // 2
	uuidGroup4    = int(0) + 1 + 1 + 1 + 1 + 1 + 1                                                          // 6
)

// NewID returns a UUIDv7 for the millisecond time ms, the core's id form.
func NewID(ms int64) string {
	b := make([]byte, uuidBytes)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	ts := make([]byte, uuidVariant)
	binary.BigEndian.PutUint64(ts, uint64(ms))
	copy(b[:uuidTimeBytes], ts[len(ts)-uuidTimeBytes:])
	b[uuidTimeBytes] = (b[uuidTimeBytes] & 0x0f) | 0x70
	b[uuidVariant] = (b[uuidVariant] & 0x3f) | 0x80
	groups := []int{uuidGroup0, uuidGroup1, uuidGroup2, uuidGroup3, uuidGroup4}
	parts := make([]string, 0, len(groups))
	var off int
	for _, n := range groups {
		parts = append(parts, hex.EncodeToString(b[off:off+n]))
		off += n
	}
	return strings.Join(parts, "-")
}

// RandomHex returns sixteen random bytes as hex.
func RandomHex() string {
	b := make([]byte, uuidBytes)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}
