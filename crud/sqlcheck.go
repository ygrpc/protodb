package crud

import (
	"fmt"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/puzpuzpuz/xsync/v4"
	"google.golang.org/protobuf/reflect/protoreflect"
)

// ColumnNameCheckMethod enum of  ColumnNameCheckMethod
// 0: strict, in key column
// 1: in where,or in result column
type ColumnNameCheckMethod int

const (
	ColumnNameCheckMethodStrict ColumnNameCheckMethod = iota
	ColumnNameCheckMethodInWhereOrResult
)

const (
	maxSQLExpressionLength = 1024
	maxSQLExpressionDepth  = 32
)

var sqlExpressionFunctionWhitelist = xsync.NewMap[string, struct{}]()

func init() {
	for _, name := range []string{
		"lower", "upper", "trim", "coalesce", "count", "sum", "min", "max",
		"avg", "abs", "round", "to_char", "date_trunc",
	} {
		sqlExpressionFunctionWhitelist.Store(name, struct{}{})
	}
}

// RegisterSQLExpressionFunction 动态添加允许在查询结果表达式中调用的 SQL 函数。
// 只有显式加入白名单后，pg_*、lo_* 等高风险函数才会被允许，调用方应审慎授权。
func RegisterSQLExpressionFunction(name string) error {
	normalized, err := normalizeSQLExpressionFunctionName(name)
	if err != nil {
		return err
	}
	sqlExpressionFunctionWhitelist.Store(normalized, struct{}{})
	return nil
}

// UnregisterSQLExpressionFunction 动态移除查询结果表达式的函数白名单项。
func UnregisterSQLExpressionFunction(name string) bool {
	normalized, err := normalizeSQLExpressionFunctionName(name)
	if err != nil {
		return false
	}
	_, existed := sqlExpressionFunctionWhitelist.LoadAndDelete(normalized)
	return existed
}

// IsSQLExpressionFunctionAllowed 查询函数是否位于表达式白名单中。
func IsSQLExpressionFunctionAllowed(name string) bool {
	normalized, err := normalizeSQLExpressionFunctionName(name)
	if err != nil {
		return false
	}
	_, ok := sqlExpressionFunctionWhitelist.Load(normalized)
	return ok
}

// AllowedSQLExpressionFunctions 返回当前表达式函数白名单快照。
func AllowedSQLExpressionFunctions() []string {
	result := make([]string, 0)
	sqlExpressionFunctionWhitelist.Range(func(key string, _ struct{}) bool {
		result = append(result, key)
		return true
	})
	sort.Strings(result)
	return result
}

func normalizeSQLExpressionFunctionName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", fmt.Errorf("sql expression function name is empty")
	}
	for i, c := range name {
		if c > 127 || !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '_' || i > 0 && c >= '0' && c <= '9') {
			return "", fmt.Errorf("sql expression function name %q contains invalid character", name)
		}
	}
	return strings.ToLower(name), nil
}

func checkSQLColumnsIsNoInjection(columns []string, checkMethod ColumnNameCheckMethod) (err error) {
	for _, column := range columns {
		switch checkMethod {
		case ColumnNameCheckMethodStrict:
			err = checkSQLColumnsIsNoInjectionStrict(column)
		case ColumnNameCheckMethodInWhereOrResult:
			err = checkSQLColumnsIsNoInjectionInWhere(column)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func checkSQLColumnsIsNoInjectionStrict(columnName string) error {
	return validateIdentifier(columnName)
}

func checkSQLColumnsIsNoInjectionInWhere(columnName string) error {
	return validateExpression(columnName)
}

// Strict identifier (alphanumeric, _, .)
func validateIdentifier(name string) error {
	if name == "*" {
		return nil
	}
	if len(name) == 0 {
		return fmt.Errorf("identifier empty")
	}

	isAllDigits := true
	for _, c := range name {
		if c < 128 {
			if (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || c == '_' || c == '.' {
				isAllDigits = false
				continue
			}
			if c >= '0' && c <= '9' {
				continue
			}
			return fmt.Errorf("identifier %s contains invalid character %c", name, c)
		}

		if unicode.IsLetter(c) {
			isAllDigits = false
		} else if !unicode.IsDigit(c) {
			return fmt.Errorf("identifier %s contains invalid character %c", name, c)
		}
	}

	if isAllDigits {
		return fmt.Errorf("identifier %s contains only digits", name)
	}

	return nil
}

type sqlExpressionTokenKind uint8

const (
	sqlExprTokenIdentifier sqlExpressionTokenKind = iota
	sqlExprTokenNumber
	sqlExprTokenString
	sqlExprTokenSymbol
)

type sqlExpressionToken struct {
	kind  sqlExpressionTokenKind
	value string
}

func tokenizeSQLExpression(expr string) ([]sqlExpressionToken, error) {
	if len(expr) == 0 {
		return nil, fmt.Errorf("expression empty")
	}
	if len(expr) > maxSQLExpressionLength {
		return nil, fmt.Errorf("expression exceeds %d bytes", maxSQLExpressionLength)
	}

	tokens := make([]sqlExpressionToken, 0, len(expr)/2+1)
	for i := 0; i < len(expr); {
		c := expr[i]
		if c == ' ' || c == '\t' || c == '\r' || c == '\n' {
			i++
			continue
		}

		if c == '\'' {
			end := i + 1
			closed := false
			for end < len(expr) {
				ch := expr[end]
				if ch == '\'' {
					if end+1 < len(expr) && expr[end+1] == '\'' {
						end += 2
						continue
					}
					closed = true
					end++
					break
				}
				if ch == '\\' {
					return nil, fmt.Errorf("expression string literal contains ambiguous backslash escape")
				}
				if ch < 0x20 || ch == 0x7f {
					return nil, fmt.Errorf("expression string literal contains control character")
				}
				end++
			}
			if !closed {
				return nil, fmt.Errorf("expression has unterminated string literal")
			}
			tokens = append(tokens, sqlExpressionToken{kind: sqlExprTokenString, value: expr[i:end]})
			i = end
			continue
		}

		if c == '-' && i+1 < len(expr) && expr[i+1] == '-' {
			return nil, fmt.Errorf("expression contains comment identifier '--'")
		}
		if c == '/' && i+1 < len(expr) && expr[i+1] == '*' {
			return nil, fmt.Errorf("expression contains comment identifier '/*'")
		}

		if isSQLExpressionIdentStart(c) {
			end := i + 1
			for end < len(expr) && isSQLExpressionIdentPart(expr[end]) {
				end++
			}
			tokens = append(tokens, sqlExpressionToken{kind: sqlExprTokenIdentifier, value: expr[i:end]})
			i = end
			continue
		}

		if c >= '0' && c <= '9' || c == '.' && i+1 < len(expr) && expr[i+1] >= '0' && expr[i+1] <= '9' {
			end := scanSQLExpressionNumber(expr, i)
			tokens = append(tokens, sqlExpressionToken{kind: sqlExprTokenNumber, value: expr[i:end]})
			i = end
			continue
		}

		for _, op := range []string{"->>", "::", "->", ">=", "<=", "<>", "!=", "||"} {
			if strings.HasPrefix(expr[i:], op) {
				tokens = append(tokens, sqlExpressionToken{kind: sqlExprTokenSymbol, value: op})
				i += len(op)
				goto nextToken
			}
		}

		if strings.ContainsRune("()+-*/%[],=<>", rune(c)) {
			tokens = append(tokens, sqlExpressionToken{kind: sqlExprTokenSymbol, value: string(c)})
			i++
			continue
		}

		return nil, fmt.Errorf("expression contains invalid character %q", c)
	nextToken:
	}

	if len(tokens) == 0 {
		return nil, fmt.Errorf("expression empty")
	}
	return tokens, nil
}

func isSQLExpressionIdentStart(c byte) bool {
	return c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c == '_' || c >= utf8.RuneSelf
}

func isSQLExpressionIdentPart(c byte) bool {
	return isSQLExpressionIdentStart(c) || c >= '0' && c <= '9'
}

func scanSQLExpressionNumber(expr string, start int) int {
	i := start
	for i < len(expr) && expr[i] >= '0' && expr[i] <= '9' {
		i++
	}
	if i < len(expr) && expr[i] == '.' {
		i++
		for i < len(expr) && expr[i] >= '0' && expr[i] <= '9' {
			i++
		}
	}
	if i < len(expr) && (expr[i] == 'e' || expr[i] == 'E') {
		exp := i + 1
		if exp < len(expr) && (expr[exp] == '+' || expr[exp] == '-') {
			exp++
		}
		digits := exp
		for digits < len(expr) && expr[digits] >= '0' && expr[digits] <= '9' {
			digits++
		}
		if digits > exp {
			i = digits
		}
	}
	return i
}

var blockedSQLExpressionKeywords = map[string]struct{}{
	"or": {}, "and": {}, "from": {}, "join": {}, "drop": {}, "exec": {},
	"union": {}, "alter": {}, "grant": {}, "sleep": {}, "select": {}, "update": {},
	"delete": {}, "insert": {}, "revoke": {}, "execute": {}, "prepare": {}, "declare": {},
	"truncate": {}, "pg_sleep": {}, "benchmark": {}, "where": {}, "having": {}, "limit": {},
	"offset": {}, "into": {}, "with": {}, "copy": {}, "create": {}, "set": {},
	"case": {}, "when": {}, "then": {}, "else": {}, "end": {}, "not": {},
	"in": {}, "is": {}, "exists": {}, "like": {}, "cast": {}, "order": {},
	"group": {}, "distinct": {}, "over": {}, "partition": {}, "window": {}, "returning": {},
}

var allowedSQLExpressionLiterals = map[string]struct{}{
	"null": {}, "true": {}, "false": {},
}

var allowedSQLCastTypes = map[string]struct{}{
	"text": {}, "varchar": {}, "char": {}, "character": {}, "int": {}, "integer": {},
	"int2": {}, "int4": {}, "int8": {}, "smallint": {}, "bigint": {}, "numeric": {},
	"decimal": {}, "real": {}, "float": {}, "float4": {}, "float8": {}, "double": {},
	"boolean": {}, "bool": {}, "date": {}, "time": {}, "timestamp": {}, "timestamptz": {},
	"uuid": {}, "json": {}, "jsonb": {}, "bytea": {}, "blob": {}, "inet": {},
}

func validateExpression(expr string) error {
	return validateExpressionForMessage(expr, nil)
}

func isSQLExpressionValue(token sqlExpressionToken) bool {
	return token.kind == sqlExprTokenIdentifier || token.kind == sqlExprTokenNumber || token.kind == sqlExprTokenString
}

func validateExpressionForMessage(expr string, msgDesc protoreflect.MessageDescriptor) error {
	if expr == "*" {
		return nil
	}
	tokens, err := tokenizeSQLExpression(expr)
	if err != nil {
		return err
	}

	exprEnd, err := stripSQLExpressionAlias(tokens)
	if err != nil {
		return err
	}
	if exprEnd == 0 {
		return fmt.Errorf("expression empty")
	}

	parenDepth := 0
	bracketDepth := 0
	afterCast := false
	for i := 0; i < exprEnd; i++ {
		tok := tokens[i]
		if afterCast {
			if tok.kind != sqlExprTokenIdentifier {
				return fmt.Errorf("expression cast operator requires type name, got %q", tok.value)
			}
			lowerName := strings.ToLower(tok.value)
			if _, ok := allowedSQLCastTypes[lowerName]; !ok {
				return fmt.Errorf("expression uses unsupported cast type %q", tok.value)
			}
			afterCast = false
			continue
		}
		if tok.kind == sqlExprTokenSymbol {
			switch tok.value {
			case "(":
				parenDepth++
				if parenDepth > maxSQLExpressionDepth {
					return fmt.Errorf("expression nesting exceeds %d levels", maxSQLExpressionDepth)
				}
			case ")":
				parenDepth--
				if parenDepth < 0 {
					return fmt.Errorf("expression has unbalanced parentheses")
				}
			case "[":
				bracketDepth++
				if bracketDepth > maxSQLExpressionDepth {
					return fmt.Errorf("expression nesting exceeds %d levels", maxSQLExpressionDepth)
				}
			case "]":
				bracketDepth--
				if bracketDepth < 0 {
					return fmt.Errorf("expression has unbalanced brackets")
				}
			case "::":
				afterCast = true
			}
			continue
		}

		if tok.kind != sqlExprTokenIdentifier {
			continue
		}

		lowerName := strings.ToLower(tok.value)
		isFunctionCall := i+1 < exprEnd && tokens[i+1].kind == sqlExprTokenSymbol && tokens[i+1].value == "("
		if msgDesc != nil && !isFunctionCall && expressionMessageHasField(msgDesc, tok.value) {
			continue
		}
		if _, blocked := blockedSQLExpressionKeywords[lowerName]; blocked {
			return fmt.Errorf("expression contains dangerous keyword %q", tok.value)
		}
		if _, literal := allowedSQLExpressionLiterals[lowerName]; literal {
			continue
		}

		if isFunctionCall {
			if !IsSQLExpressionFunctionAllowed(lowerName) {
				return fmt.Errorf("expression function %q is not in whitelist", tok.value)
			}
			continue
		}

		if msgDesc != nil && !expressionMessageHasField(msgDesc, tok.value) {
			return fmt.Errorf("expression identifier %q is not a field of message %s", tok.value, msgDesc.FullName())
		}
	}

	if afterCast {
		return fmt.Errorf("expression cast operator has no type")
	}
	for i := 1; i < exprEnd; i++ {
		previous, current := tokens[i-1], tokens[i]
		if isSQLExpressionValue(previous) && isSQLExpressionValue(current) {
			return fmt.Errorf("expression has adjacent values %q and %q", previous.value, current.value)
		}
	}
	if parenDepth != 0 {
		return fmt.Errorf("expression has unbalanced parentheses")
	}
	if bracketDepth != 0 {
		return fmt.Errorf("expression has unbalanced brackets")
	}
	return nil
}

func stripSQLExpressionAlias(tokens []sqlExpressionToken) (int, error) {
	parenDepth := 0
	bracketDepth := 0
	for i, tok := range tokens {
		if tok.kind == sqlExprTokenSymbol {
			switch tok.value {
			case "(":
				parenDepth++
			case ")":
				parenDepth--
			case "[":
				bracketDepth++
			case "]":
				bracketDepth--
			}
			continue
		}
		if tok.kind != sqlExprTokenIdentifier || !strings.EqualFold(tok.value, "as") || parenDepth != 0 || bracketDepth != 0 {
			continue
		}
		if i != len(tokens)-2 || tokens[i+1].kind != sqlExprTokenIdentifier {
			return 0, fmt.Errorf("expression alias must appear at the end")
		}
		alias := tokens[i+1].value
		if _, blocked := blockedSQLExpressionKeywords[strings.ToLower(alias)]; blocked {
			return 0, fmt.Errorf("expression alias %q is a dangerous keyword", alias)
		}
		return i, nil
	}
	return len(tokens), nil
}

func expressionMessageHasField(msgDesc protoreflect.MessageDescriptor, name string) bool {
	fields := msgDesc.Fields()
	for i := 0; i < fields.Len(); i++ {
		fieldDesc := fields.Get(i)
		if strings.EqualFold(name, string(fieldDesc.Name())) || strings.EqualFold(name, fieldDesc.TextName()) {
			return true
		}
	}
	return false
}
