package testrun

import (
	"fmt"
	"maps"
	"strconv"

	f "github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/ir"
)

func rowType(ex f.Expr, pkg *testPackage) string {
	switch x := ex.(type) {
	case *f.IntLitExpr:
		if x.Suffix != "" {
			return x.Suffix
		}
		return "integer"
	case *f.FloatLitExpr:
		return "float"
	case *f.StringLitExpr:
		return "str"
	case *f.BoolLitExpr:
		return "bool"
	case *f.StructLitExpr:
		return x.TypeName
	case *f.CastExpr:
		return x.TypeRef.String()
	case *f.BinaryExpr:
		switch x.Op {
		case "==", "!=", "<", ">", "<=", ">=", "&&", "||":
			return "bool"
		}
		return rowType(x.Left, pkg)
	case *f.UnaryExpr:
		return rowType(x.Operand, pkg)
	case *f.ParenExpr:
		return rowType(x.Inner, pkg)
	case *f.ArrayLitExpr:
		if len(x.Elems) > 0 {
			elem := rowType(x.Elems[0], pkg)
			for _, v := range x.Elems[1:] {
				if rowType(v, pkg) != elem {
					return ""
				}
			}
			return fmt.Sprintf("[%d]%s", len(x.Elems), elem)
		}
	case *f.CallExpr:
		if id, ok := x.Callee.(*f.IdentExpr); ok && pkg.funcs[id.Name] != nil {
			return pkg.funcs[id.Name].RetType.String()
		}
	}
	return fmt.Sprintf("%T", ex)
}

func expandTable(c DiscoveredCase, d *f.TableDecl) ([]DiscoveredCase, error) {
	if len(d.Rows) == 0 {
		return nil, fmt.Errorf("KD8202: empty table %s", d.Name)
	}
	var schema map[string]string
	names := map[string]bool{}
	var cases []DiscoveredCase
	for i, row := range d.Rows {
		fields := map[string]string{}
		name := strconv.Itoa(i)
		for _, field := range row.Fields {
			if _, ok := fields[field.Name]; ok {
				return nil, fmt.Errorf("KD8202: duplicate field %s", field.Name)
			}
			fields[field.Name] = rowType(field.Value, c.pkg)
			if fields[field.Name] == "" {
				return nil, fmt.Errorf("KD8202: inconsistent element types in %s", field.Name)
			}
			if field.Name == "name" {
				lit, ok := field.Value.(*f.StringLitExpr)
				if !ok || lit.Val == "" {
					return nil, fmt.Errorf("KD8202: row name must be a nonempty string literal")
				}
				name = lit.Val
			}
		}
		if names[name] {
			return nil, fmt.Errorf("KD8202: duplicate row name %s", name)
		}
		names[name] = true
		if i == 0 {
			schema = fields
		} else if !maps.Equal(schema, fields) {
			return nil, fmt.Errorf("KD8202: %s/%s incompatible fields: expected %v, got %v", d.Name, name, schema, fields)
		}
		item := c
		item.RowName = name
		item.RowIndex = i
		item.Line = row.Pos.Line
		item.OriginID = row.OriginID
		item.ID = ir.DeterministicCaseID(c.Package, c.Kind, d.Name, name)
		item.table = d
		item.body = d.Body
		cases = append(cases, item)
	}
	return cases, nil
}

func (e *evaluator) runRow(c DiscoveredCase) {
	fields := bindings{}
	for _, field := range c.table.Rows[c.RowIndex].Fields {
		fields[field.Name] = e.expr(field.Value)
	}
	e.local()[c.table.RowParam] = mirVal{kind: vkStruct, fields: fields}
	e.block(c.body)
}
