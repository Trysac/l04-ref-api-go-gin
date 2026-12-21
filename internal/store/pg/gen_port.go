//go:build ignore

// gen_port writes port_gen.go: one Port method per db.Querier method, converting the local-lite
// value types to the generated PostgreSQL ones and back, field by field (ADR 0007). Run with
// `go generate ./internal/store/pg/`. Unknown type pairs stop the generator, so a schema change
// that needs a new conversion cannot slip through.
package main

import (
	"bytes"
	"fmt"
	"go/format"
	"os"
	"reflect"
	"sort"
	"strings"

	"github.com/Trysac/l04-ref-api-go-gin/internal/store/db"
	"github.com/Trysac/l04-ref-api-go-gin/internal/store/pg"
)

// scalar maps "local-lite type -> PostgreSQL type" to the conversion each way.
var scalar = map[string][2]string{
	"int64 -> bool":                        {"boolOf(%s)", "intOfBool(%s)"},
	"int64 -> int32":                       {"i32(%s)", "int64(%s)"},
	"sql.NullInt64 -> pgtype.Int4":         {"int4Of(%s)", "nullOfInt4(%s)"},
	"sql.NullString -> *string":            {"ptrOf(%s)", "nullOfPtr(%s)"},
	"sql.NullString -> pgtype.Text":        {"textOf(%s)", "nullOfText(%s)"},
	"sql.NullString -> pgtype.Timestamptz": {"tsOfNull(%s)", "nullOfTS(%s)"},
	"string -> []uint8":                    {"[]byte(%s)", "string(%s)"},
	"string -> pgtype.Timestamptz":         {"tsOf(%s)", "strOfTS(%s)"},
}

type gen struct {
	funcs map[string]string // name -> body of struct converters
}

// typ names t as seen from package pg.
func typ(t reflect.Type) string { return strings.ReplaceAll(t.String(), "pg.", "") }

// rowType is a generated params or row struct (not a sql.Null* or pgtype value).
func rowType(t reflect.Type) bool {
	return strings.HasSuffix(t.PkgPath(), "/internal/store/db") || strings.HasSuffix(t.PkgPath(), "/internal/store/pg")
}

// conv returns the expression converting expr of type from into type to (toPG: local -> pg).
func (g *gen) conv(from, to reflect.Type, expr string, toPG bool) string {
	if from == to {
		return expr
	}
	if from.Kind() == reflect.Slice && to.Kind() == reflect.Slice && from.Elem().Kind() == reflect.Struct {
		name := g.structConv(from.Elem(), to.Elem(), toPG)
		return fmt.Sprintf("mapSlice(%s, %s)", expr, name)
	}
	if from.Kind() == reflect.Struct && to.Kind() == reflect.Struct && from.PkgPath() != to.PkgPath() &&
		rowType(from) && rowType(to) {
		return fmt.Sprintf("%s(%s)", g.structConv(from, to, toPG), expr)
	}
	key := from.String() + " -> " + to.String()
	idx := 0
	if !toPG {
		key, idx = to.String()+" -> "+from.String(), 1
	}
	c, ok := scalar[key]
	if !ok {
		panic("gen_port: no conversion for " + key)
	}
	return fmt.Sprintf(c[idx], expr)
}

func (g *gen) structConv(from, to reflect.Type, toPG bool) string {
	name := "fromPG" + from.Name()
	if toPG {
		name = "toPG" + from.Name()
	}
	if _, done := g.funcs[name]; done {
		return name
	}
	g.funcs[name] = "" // recursion guard
	var b strings.Builder
	fmt.Fprintf(&b, "func %s(x %s) %s {\n\treturn %s{\n", name, typ(from), typ(to), typ(to))
	for i := 0; i < from.NumField(); i++ {
		f := from.Field(i)
		tf, ok := to.FieldByName(f.Name)
		if !ok {
			panic("gen_port: field " + from.Name() + "." + f.Name + " has no PostgreSQL counterpart")
		}
		fmt.Fprintf(&b, "\t\t%s: %s,\n", f.Name, g.conv(f.Type, tf.Type, "x."+f.Name, toPG))
	}
	if from.NumField() != to.NumField() {
		panic("gen_port: field count differs for " + from.Name())
	}
	b.WriteString("\t}\n}\n")
	g.funcs[name] = b.String()
	return name
}

func main() {
	port := reflect.TypeOf((*db.Querier)(nil)).Elem()
	impl := reflect.TypeOf(&pg.Queries{})
	g := &gen{funcs: map[string]string{}}
	var methods bytes.Buffer
	for i := 0; i < port.NumMethod(); i++ {
		m := port.Method(i)
		pm, ok := impl.MethodByName(m.Name)
		if !ok {
			panic("gen_port: pg.Queries has no " + m.Name)
		}
		_, lockable := impl.MethodByName(m.Name + "ForUpdate")
		var params, args []string
		params = append(params, "ctx context.Context")
		args = append(args, "ctx")
		for j := 1; j < m.Type.NumIn(); j++ {
			arg := fmt.Sprintf("a%d", j)
			params = append(params, arg+" "+m.Type.In(j).String())
			args = append(args, g.conv(m.Type.In(j), pm.Type.In(j+1), arg, true))
		}
		outs := m.Type.NumOut()
		call := func(name string) string { return fmt.Sprintf("p.q.%s(%s)", name, strings.Join(args, ", ")) }
		fmt.Fprintf(&methods, "// %s implements db.Querier.\n", m.Name)
		if outs == 1 {
			fmt.Fprintf(&methods, "func (p Port) %s(%s) error {\n\treturn portErr(%s)\n}\n\n",
				m.Name, strings.Join(params, ", "), call(m.Name))
			continue
		}
		res := m.Type.Out(0)
		fmt.Fprintf(&methods, "func (p Port) %s(%s) (%s, error) {\n", m.Name, strings.Join(params, ", "), res.String())
		if lockable { // inside a write transaction the read locks its row
			fmt.Fprintf(&methods, "\tvar r %s\n\tvar err error\n\tif p.tx {\n\t\tr, err = %s\n\t} else {\n\t\tr, err = %s\n\t}\n",
				typ(pm.Type.Out(0)), call(m.Name+"ForUpdate"), call(m.Name))
		} else {
			fmt.Fprintf(&methods, "\tr, err := %s\n", call(m.Name))
		}
		fmt.Fprintf(&methods, "\tif err != nil {\n\t\tvar zero %s\n\t\treturn zero, portErr(err)\n\t}\n", res.String())
		fmt.Fprintf(&methods, "\treturn %s, nil\n}\n\n", g.conv(pm.Type.Out(0), res, "r", false))
	}
	var out bytes.Buffer
	out.WriteString("// Code generated by gen_port.go. DO NOT EDIT.\n\npackage pg\n\n")
	out.WriteString("import (\n\t\"context\"\n\t\"database/sql\"\n\n\t\"github.com/Trysac/l04-ref-api-go-gin/internal/store/db\"\n)\n\n")
	out.WriteString("var _ db.Querier = Port{}\n\nvar _ = sql.ErrNoRows\n\n")
	out.Write(methods.Bytes())
	names := make([]string, 0, len(g.funcs))
	for n := range g.funcs {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		out.WriteString(g.funcs[n] + "\n")
	}
	src, err := format.Source(out.Bytes())
	if err != nil {
		_ = os.WriteFile("port_gen.go.broken", out.Bytes(), 0o600)
		panic(err)
	}
	if err := os.WriteFile("port_gen.go", src, 0o600); err != nil {
		panic(err)
	}
}
