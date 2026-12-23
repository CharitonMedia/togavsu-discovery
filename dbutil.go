package discovery

import (
	"database/sql"

	"github.com/jackc/pgx/v5/pgtype"
)

// textArray scans a TEXT[] column into dst. Each call uses its own pgtype.Map
// because pgtype.Map lazily initializes its reflect lookup table without a lock.
func textArray(dst *[]string) sql.Scanner { return pgtype.NewMap().SQLScanner(dst) }

// textArrayValue encodes a []string for a TEXT[] parameter. Nil becomes empty.
func textArrayValue(v []string) any {
	if v == nil {
		v = []string{}
	}
	return v
}
