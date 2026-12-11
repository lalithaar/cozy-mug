package appgen

import (
	"fmt"
	"go/ast"
	"strings"
)

// RenderDDL renders one model's CREATE TABLE plus its index statements for a
// dialect ("sqlite" or "postgres").
func RenderDDL(m Model, dialect string) string {
	var lines []string
	var indexes []string
	for _, c := range m.Cols {
		if c.Auto {
			if dialect == "postgres" {
				lines = append(lines, c.Name+" BIGSERIAL PRIMARY KEY")
			} else {
				lines = append(lines, c.Name+" INTEGER PRIMARY KEY")
			}
			continue
		}
		typ, err := ScalarSQL(c.Expr, dialect)
		if err != nil {
			continue
		}
		line := c.Name + " " + typ
		if !IsPointer(c.Expr) {
			line += " NOT NULL"
		}
		lines = append(lines, line)
		if c.Unique {
			indexes = append(indexes, fmt.Sprintf("CREATE UNIQUE INDEX IF NOT EXISTS uniq_%s_%s ON %s (%s)", m.Table, c.Name, m.Table, c.Name))
		} else if c.Index {
			indexes = append(indexes, fmt.Sprintf("CREATE INDEX IF NOT EXISTS idx_%s_%s ON %s (%s)", m.Table, c.Name, m.Table, c.Name))
		}
	}
	create := fmt.Sprintf("CREATE TABLE IF NOT EXISTS %s (\n  %s\n)", m.Table, strings.Join(lines, ",\n  "))
	stmts := []string{create}
	stmts = append(stmts, indexes...)
	return strings.Join(stmts, ";\n\n") + ";"
}

// RenderMigration renders every model's DDL for a dialect, in the slice order.
func RenderMigration(models []Model, dialect string) string {
	var blocks []string
	for _, m := range models {
		blocks = append(blocks, RenderDDL(m, dialect))
	}
	return strings.Join(blocks, "\n\n")
}

// ScalarSQL maps a Go scalar type expression to its column type in dialect.
func ScalarSQL(expr ast.Expr, dialect string) (string, error) {
	e := expr
	if s, ok := e.(*ast.StarExpr); ok {
		e = s.X
	}
	if arr, ok := e.(*ast.ArrayType); ok && arr.Len == nil {
		if id, ok := arr.Elt.(*ast.Ident); ok && (id.Name == "byte" || id.Name == "uint8") {
			return "BLOB", nil
		}
		return "", fmt.Errorf("unsupported slice column")
	}
	switch TypeExprName(e) {
	case "string":
		return "TEXT", nil
	case "bool":
		if dialect == "postgres" {
			return "BOOLEAN", nil
		}
		return "INTEGER", nil
	case "int", "int8", "int16", "int32":
		return "INTEGER", nil
	case "int64":
		if dialect == "postgres" {
			return "BIGINT", nil
		}
		return "INTEGER", nil
	case "uint", "uint8", "uint16", "uint32":
		return "INTEGER", nil
	case "uint64":
		if dialect == "postgres" {
			return "BIGINT", nil
		}
		return "INTEGER", nil
	case "float32":
		return "REAL", nil
	case "float64":
		if dialect == "postgres" {
			return "DOUBLE PRECISION", nil
		}
		return "REAL", nil
	case "Time":
		if dialect == "postgres" {
			return "TIMESTAMPTZ", nil
		}
		return "TEXT", nil
	case "byte":
		return "BLOB", nil
	}
	return "", fmt.Errorf("unsupported type %s", TypeExprName(e))
}

// TypeExprName returns the bare type name of an expression.
func TypeExprName(e ast.Expr) string {
	switch t := e.(type) {
	case *ast.Ident:
		return t.Name
	case *ast.SelectorExpr:
		return t.Sel.Name
	}
	return ""
}

// IsPointer reports whether the column type is a pointer (nullable).
func IsPointer(expr ast.Expr) bool {
	_, ok := expr.(*ast.StarExpr)
	return ok
}
