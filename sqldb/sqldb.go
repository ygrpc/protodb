package sqldb

import (
	"database/sql"
	"log"
	"reflect"
	"runtime"
	"strconv"
	"time"
	"weak"

	"github.com/ygrpc/protodb/protosql"

	"github.com/puzpuzpuz/xsync/v4"
)

type TDBDialect int

const (
	Unknown  TDBDialect = 0
	Postgres TDBDialect = 1
	Mysql    TDBDialect = 2
	SQLite   TDBDialect = 3
	Oracle   TDBDialect = 4
)

type TDBDialectCacheItem struct {
	DB          *sql.DB
	Dialect     TDBDialect
	Placeholder protosql.SQLPlaceholder
	CacheTime   time.Time
}

type dbDialectCacheEntry struct {
	Dialect     TDBDialect
	Placeholder protosql.SQLPlaceholder
	CacheTime   time.Time
}

var dbDialectCache = xsync.NewMap[weak.Pointer[sql.DB], dbDialectCacheEntry]()

// Placeholder get placeholder of db dialect
func (this TDBDialect) Placeholder() protosql.SQLPlaceholder {
	switch this {
	case Postgres:
		return protosql.SQL_DOLLAR
	case Mysql:
		return protosql.SQL_QUESTION
	case SQLite:
		return protosql.SQL_QUESTION
	}
	return protosql.SQL_QUESTION

}

func (this TDBDialect) String() string {
	switch this {
	case Postgres:
		return "Postgres"
	case Mysql:
		return "Mysql"
	case SQLite:
		return "SQLite"
	}
	return "Unknown TDBDialect:" + strconv.Itoa(int(this))

}

// GetDBDialect get db dialect of sql.db
func GetDBDialect(db *sql.DB) (dialect TDBDialect) {

	driver := GetDBDriverName(db)

	switch driver {
	case "*stdlib.Driver":
		//pgx stdlib driver,
		return Postgres
	case "*pq.Driver":
		//lib/pq driver
		return Postgres
	case "*mysql.MySQLDriver":
		// github.com/go-sql-driver/mysql
		return Mysql
	case "*sqlite3.SQLiteDriver":
		//mattn/go-sqlite3 driver
		return SQLite
	case "*sqlite.Driver":
		//modernc.org/sqlite driver
		return SQLite
	}
	//todo: compare driver string to known driver names

	log.Printf("not know db dialect for driver: %s", driver)

	return Unknown
}

// GetDBPlaceholder get placeholder of sql.db
func GetDBPlaceholder(db *sql.DB) protosql.SQLPlaceholder {
	dialect := GetDBDialect(db)

	return dialect.Placeholder()
}

func loadOrStoreDBDialectCache(db *sql.DB) TDBDialectCacheItem {
	if db == nil {
		return TDBDialectCacheItem{
			Dialect:     Unknown,
			Placeholder: Unknown.Placeholder(),
			CacheTime:   time.Now(),
		}
	}
	key := weak.Make(db)
	if entry, ok := dbDialectCache.Load(key); ok {
		return TDBDialectCacheItem{
			DB:          db,
			Dialect:     entry.Dialect,
			Placeholder: entry.Placeholder,
			CacheTime:   entry.CacheTime,
		}
	}

	dialect := GetDBDialect(db)
	entry := dbDialectCacheEntry{
		Dialect:     dialect,
		Placeholder: dialect.Placeholder(),
		CacheTime:   time.Now(),
	}
	if actual, loaded := dbDialectCache.LoadOrStore(key, entry); loaded {
		entry = actual
	} else {
		runtime.AddCleanup(db, func(k weak.Pointer[sql.DB]) {
			dbDialectCache.Delete(k)
		}, key)
	}
	return TDBDialectCacheItem{
		DB:          db,
		Dialect:     entry.Dialect,
		Placeholder: entry.Placeholder,
		CacheTime:   entry.CacheTime,
	}
}

// GetDBPlaceholderCache get placeholder of sql.db and cache it by db handle.
func GetDBPlaceholderCache(db *sql.DB) (protosql.SQLPlaceholder, TDBDialectCacheItem) {
	item := loadOrStoreDBDialectCache(db)
	return item.Placeholder, item
}

// GetDBDialectCache gets the dialect of sql.db and caches it by db handle.
func GetDBDialectCache(db *sql.DB) (TDBDialect, TDBDialectCacheItem) {
	item := loadOrStoreDBDialectCache(db)
	return item.Dialect, item
}

// clear db dialect cache
func ClearDBDialectCache(db *sql.DB) bool {
	if db == nil {
		return false
	}
	_, ok := dbDialectCache.LoadAndDelete(weak.Make(db))
	return ok
}

// GetDBDriverName get db driver name string of sql.db
func GetDBDriverName(db *sql.DB) string {
	if db == nil {
		return "<nil>"
	}
	driver := db.Driver()
	return reflect.TypeOf(driver).String()
}

// BuildDbTableName build db table name
func BuildDbTableName(tableName string, dbschema string, dbdialect TDBDialect) string {
	dbtableName := tableName
	if len(dbschema) == 0 {
		//use default table name
	} else {
		switch dbdialect {
		case Postgres, Oracle, Mysql:
			dbtableName = dbschema + "." + tableName
		default:
			dbtableName = dbschema + tableName
		}
	}
	return dbtableName
}

// GetExecutorDialect gets the dialect from a DB.
// If the executor is a *sql.DB, it directly detects the dialect.
// If the executor is a *DBWithDialect, it returns the stored dialect.
// If the executor is a *sql.Tx or other unknown type, it returns Unknown.
//
// For transaction support, the recommended approach is to:
// 1. Detect dialect from *sql.DB before beginning transaction
// 2. Use NewTxWithDialectType(tx, dialect) to wrap the transaction
// 3. Pass the wrapped executor to CRUD functions
func GetExecutorDialect(executor DB) TDBDialect {
	switch e := executor.(type) {
	case *sql.DB:
		dialect, _ := GetDBDialectCache(e)
		return dialect
	case *DBWithDialect:
		return e.Dialect
	default:
		return Unknown
	}
}
