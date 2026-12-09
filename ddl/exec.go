package ddl

import (
	"database/sql"
	"fmt"
	"sort"
)

// ExecSql executes the given SQL statements on the given database.
func ExecSql(db *sql.DB, sqlStats []*TDbTableInitSql) error {
	initialized := make(map[string]struct{})

	for _, stmt := range sqlStats {
		if err := initTable(db, stmt, initialized); err != nil {
			return fmt.Errorf("execSql err %s: %w", stmt.TableName, err)
		}
	}

	return nil
}

func initTable(db *sql.DB, stmt *TDbTableInitSql, initializedTable map[string]struct{}) error {
	// Skip if already initialized
	if _, done := initializedTable[stmt.TableName]; done {
		return nil
	}

	// First initialize dependencies in the order they were discovered.
	visitedDeps := make(map[string]struct{}, len(stmt.DepTableSqlItemMap))
	for _, depName := range stmt.DepTableNames {
		depStmt, ok := stmt.DepTableSqlItemMap[depName]
		if !ok {
			continue
		}
		visitedDeps[depName] = struct{}{}
		if err := initTable(db, depStmt, initializedTable); err != nil {
			return fmt.Errorf("executing dependency table %s SQL fail, %w", depName, err)
		}
	}
	if len(visitedDeps) < len(stmt.DepTableSqlItemMap) {
		depNames := make([]string, 0, len(stmt.DepTableSqlItemMap)-len(visitedDeps))
		for depName := range stmt.DepTableSqlItemMap {
			if _, ok := visitedDeps[depName]; !ok {
				depNames = append(depNames, depName)
			}
		}
		sort.Strings(depNames)
		for _, depName := range depNames {
			if err := initTable(db, stmt.DepTableSqlItemMap[depName], initializedTable); err != nil {
				return fmt.Errorf("executing dependency table %s SQL fail, %w", depName, err)
			}
		}
	}

	// Execute this table's statements
	for _, sqlStr := range stmt.SqlStr {
		if _, err := db.Exec(sqlStr); err != nil {
			return fmt.Errorf("executing SQL: %w", err)
		}
	}

	// Mark as initialized
	initializedTable[stmt.TableName] = struct{}{}
	return nil
}
