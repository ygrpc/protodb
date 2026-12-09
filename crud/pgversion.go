package crud

import (
	"database/sql"
	"errors"
	"runtime"
	"strings"
	"weak"

	"github.com/puzpuzpuz/xsync/v4"
	"github.com/ygrpc/protodb/sqldb"
)

type TpgVersion struct {
	Major int
	Minor int
}

var emptyPgVersion = TpgVersion{}
var errPgVersionNotFound = errors.New("pg version not found")

var pgversionMap = xsync.NewMap[weak.Pointer[sql.DB], TpgVersion]()

// GetPgVersion gets the PostgreSQL version from cache or database.
// db can be *sql.DB, *sql.Tx or sqldb.DB for transaction support.
// For caching purposes, if db is *sql.DB or *sqldb.DBWithDialect containing *sql.DB,
// the result is cached. For *sql.Tx, the result is not cached.
func GetPgVersion(db sqldb.DB) (version TpgVersion, err error) {
	// Try to get cache key from underlying *sql.DB
	var cacheKey *sql.DB
	switch d := db.(type) {
	case *sql.DB:
		cacheKey = d
	case *sqldb.DBWithDialect:
		cacheKey = d.RootDB
		if cacheKey == nil {
			if innerDB, ok := d.Executor.(*sql.DB); ok {
				cacheKey = innerDB
			}
		}
	}

	// Check cache if we have a valid cache key
	if cacheKey != nil {
		if v, ok := pgversionMap.Load(weak.Make(cacheKey)); ok {
			return v, nil
		}
	}

	// A transaction without a root pool cannot safely probe its own server version.
	// Use the conservative legacy SQL path rather than risk poisoning the transaction.
	isTransactionWithoutRootDB := false
	switch wrapped := db.(type) {
	case *sql.Tx:
		isTransactionWithoutRootDB = true
	case *sqldb.DBWithDialect:
		_, isTx := wrapped.Executor.(*sql.Tx)
		isTransactionWithoutRootDB = isTx && cacheKey == nil
	}
	if isTransactionWithoutRootDB {
		return emptyPgVersion, nil
	}

	// Query the database for version. Transaction wrappers prefer the root pool:
	// probing inside a failed PostgreSQL transaction would poison that transaction.
	queryDB := db
	if cacheKey != nil {
		if wrapped, ok := db.(*sqldb.DBWithDialect); ok {
			if _, isTx := wrapped.Executor.(*sql.Tx); isTx {
				queryDB = cacheKey
			}
		}
	}
	pgversion, err := SearchPgVersionInDB(queryDB)
	if err != nil {
		return emptyPgVersion, err
	}

	// Cache the result if we have a valid cache key
	if cacheKey != nil {
		key := weak.Make(cacheKey)
		if _, loaded := pgversionMap.LoadOrStore(key, pgversion); !loaded {
			runtime.AddCleanup(cacheKey, func(k weak.Pointer[sql.DB]) {
				pgversionMap.Delete(k)
			}, key)
		}
	}

	return pgversion, nil
}

// SearchPgVersionInDB queries the database to get the PostgreSQL version.
// db can be *sql.DB, *sql.Tx or sqldb.DB for transaction support.
func SearchPgVersionInDB(db sqldb.DB) (version TpgVersion, err error) {
	// Try multiple ways to get version string
	var verStr string

	// 1) SHOW server_version
	if err = db.QueryRow("SHOW server_version").Scan(&verStr); err != nil {
		// 2) SELECT current_setting('server_version')
		if err2 := db.QueryRow("SELECT current_setting('server_version')").Scan(&verStr); err2 != nil {
			// 3) SELECT version()
			var verFull string
			if err3 := db.QueryRow("SELECT version()").Scan(&verFull); err3 != nil {
				return emptyPgVersion, err
			}
			verStr = extractPgNumericVersion(verFull)
			if verStr == "" {
				return emptyPgVersion, errPgVersionNotFound
			}
		}
	}

	// Parse major.minor from verStr (e.g., "15.3", "14.10 (Debian)")
	major, minor := 0, 0
	// pick first token and split by '.'
	tok := verStr
	if idx := strings.IndexAny(tok, " \t"); idx > 0 {
		tok = tok[:idx]
	}
	parts := strings.SplitN(tok, ".", 3)
	if len(parts) > 0 {
		major = atoiPrefix(parts[0])
	}
	if len(parts) > 1 {
		minor = atoiPrefix(parts[1])
	}

	return TpgVersion{Major: major, Minor: minor}, nil
}

// extractPgNumericVersion extracts a numeric token like "15.3" from a full version string
// e.g., "PostgreSQL 15.3 on x86_64-pc-linux-gnu" -> "15.3"
func extractPgNumericVersion(s string) string {
	for _, f := range strings.Fields(s) {
		if len(f) == 0 {
			continue
		}
		// token starting with digit is likely the version token (e.g., 15.3)
		if f[0] >= '0' && f[0] <= '9' {
			return f
		}
	}
	return ""
}

// atoiPrefix converts the leading digit run of s to int (stops at first non-digit)
func atoiPrefix(s string) int {
	n := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < '0' || c > '9' {
			break
		}
		n = n*10 + int(c-'0')
	}
	return n
}
