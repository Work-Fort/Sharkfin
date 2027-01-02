// SPDX-License-Identifier: Apache-2.0
package infra

import (
	"strings"

	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/infra/postgres"
	"github.com/Work-Fort/sharkfin/pkg/infra/sqlite"
)

// Open auto-detects the database backend from the DSN and returns a Store.
//
// DSN formats:
//   - postgres://... or postgresql://...  → PostgreSQL
//   - Any file path or :memory:           → SQLite
func Open(dsn string) (domain.Store, error) {
	if IsPostgres(dsn) {
		return postgres.Open(dsn)
	}
	return sqlite.Open(dsn)
}

// IsPostgres reports whether Open takes dsn for a PostgreSQL database.
func IsPostgres(dsn string) bool {
	return strings.HasPrefix(dsn, "postgres://") || strings.HasPrefix(dsn, "postgresql://")
}
