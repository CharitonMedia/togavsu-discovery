package discovery

import (
	"database/sql"

	"github.com/jackc/pgx/v5/pgtype"
)

var pgMap = pgtype.NewMap()

// textArray scans a TEXT[] column into dst.
func textArray(dst *[]string) sql.Scanner { return pgMap.SQLScanner(dst) }

// textArrayValue encodes a []string for a TEXT[] parameter. Nil becomes empty.
func textArrayValue(v []string) any {
	if v == nil {
		v = []string{}
	}
	return v
}
