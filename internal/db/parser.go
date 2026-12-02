package db

import (
	"fmt"
	"strconv"
	"strings"
)

// Stmt 是解析后的语句。
type Stmt interface{ stmtTag() }

type CreateTableStmt struct {
	Table   string
	Columns []*Column
}

func (s *CreateTableStmt) stmtTag() {}

type CreateIndexStmt struct {
	Index   string
	Table   string
	Column  string
	Collate string
	Numeric bool
}

func (s *CreateIndexStmt) stmtTag() {}

type InsertStmt struct {
	Table  string
	Values []string
}

func (s *InsertStmt) stmtTag() {}

type OrderTerm struct {
	Column  string
	Desc    bool
	Collate string
	Numeric bool
}

type SelectStmt struct {
	Columns  []string // * 表示全部
	Table    string
	Where    *WhereClause
	Order    []OrderTerm
	GroupCol string
	Count    bool
	Explain  bool
	Limit    int // 0 表示不限制
}

func (s *SelectStmt) stmtTag() {}

type ShowTablesStmt struct{}

func (s *ShowTablesStmt) stmtTag() {}

type ShowIndexStmt struct {
	Table string
}

func (s *ShowIndexStmt) stmtTag() {}

// WhereClause 只支持单条件（AND 可串多个）。
type WhereClause struct {
	Column  string
	Op      string // =, LIKE
	Value   string
	Collate string // 条件内联 COLLATE，空串用列默认规则
}

type token2 struct {
	kind string // kw, ident, string, number, op, paren, comma, star, eof
	text string
}

func tokenize(sql string) ([]token2, error) {
	var out []token2
	runes := []rune(sql)
	i := 0
	for i < len(runes) {
		r := runes[i]
		switch {
		case r == ' ' || r == '\t' || r == '\n' || r == '\r':
			i++
		case r == '(' || r == ')' || r == ',' || r == ';':
			out = append(out, token2{kind: "op", text: string(r)})
			i++
		case r == '*':
			out = append(out, token2{kind: "star", text: "*"})
			i++
		case r == '=':
			out = append(out, token2{kind: "op", text: "="})
			i++
		case r == '\'':
			j := i + 1
			var sb strings.Builder
			for j < len(runes) && runes[j] != '\'' {
				if runes[j] == '\\' && j+1 < len(runes) {
					sb.WriteRune(runes[j+1])
					j += 2
					continue
				}
				sb.WriteRune(runes[j])
				j++
			}
			if j >= len(runes) {
				return nil, fmt.Errorf("字符串常量缺少结束引号")
			}
			out = append(out, token2{kind: "string", text: sb.String()})
			i = j + 1
		case isIdentStart(r):
			j := i
			for j < len(runes) && isIdentPart(runes[j]) {
				j++
			}
			out = append(out, token2{kind: "ident", text: string(runes[i:j])})
			i = j
		case r >= '0' && r <= '9':
			j := i
			for j < len(runes) && runes[j] >= '0' && runes[j] <= '9' {
				j++
			}
			out = append(out, token2{kind: "number", text: string(runes[i:j])})
			i = j
		default:
			return nil, fmt.Errorf("无法识别的字符 %q", string(r))
		}
	}
	out = append(out, token2{kind: "eof"})
	return out, nil
}

func isIdentStart(r rune) bool {
	return r == '_' || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || r > 127
}

func isIdentPart(r rune) bool {
	return isIdentStart(r) || (r >= '0' && r <= '9')
}

type parser struct {
	toks []token2
	pos  int
}

func (p *parser) peek() token2 { return p.toks[p.pos] }
func (p *parser) next() token2 {
	t := p.toks[p.pos]
	p.pos++
	return t
}

func (p *parser) expectKeyword(kw string) error {
	t := p.next()
	if t.kind != "ident" || !strings.EqualFold(t.text, kw) {
		return fmt.Errorf("语法错误：期望 %s，实际是 %q", kw, t.text)
	}
	return nil
}

func (p *parser) isKeyword(kw string) bool {
	t := p.peek()
	return t.kind == "ident" && strings.EqualFold(t.text, kw)
}

func (p *parser) expectIdent() (string, error) {
	t := p.next()
	if t.kind != "ident" {
		return "", fmt.Errorf("语法错误：期望标识符，实际是 %q", t.text)
	}
	return t.text, nil
}

// Parse 解析一条 SQL 语句。
func Parse(sql string) (Stmt, error) {
	toks, err := tokenize(strings.TrimSpace(sql))
	if err != nil {
		return nil, err
	}
	p := &parser{toks: toks}
	t := p.peek()
	if t.kind != "ident" {
		return nil, fmt.Errorf("语法错误：语句必须以关键字开头")
	}
	switch strings.ToUpper(t.text) {
	case "CREATE":
		return p.parseCreate()
	case "INSERT":
		return p.parseInsert()
	case "SELECT", "EXPLAIN":
		return p.parseSelect()
	case "SHOW":
		return p.parseShow()
	default:
		return nil, fmt.Errorf("不支持的语句: %s", t.text)
	}
}

func (p *parser) parseCreate() (Stmt, error) {
	p.next() // CREATE
	if p.isKeyword("TABLE") {
		p.next()
		name, err := p.expectIdent()
		if err != nil {
			return nil, err
		}
		if t := p.next(); t.text != "(" {
			return nil, fmt.Errorf("语法错误：期望 (，实际是 %q", t.text)
		}
		var cols []*Column
		for {
			colName, err := p.expectIdent()
			if err != nil {
				return nil, err
			}
			typeTok := p.next()
			if typeTok.kind != "ident" {
				return nil, fmt.Errorf("语法错误：缺少列类型")
			}
			col := &Column{Name: colName}
			switch strings.ToUpper(typeTok.text) {
			case "TEXT", "VARCHAR", "STRING":
				col.Type = TextType
			case "INT", "INTEGER":
				col.Type = IntType
			default:
				return nil, fmt.Errorf("不支持的列类型 %s", typeTok.text)
			}
			// 列尾选项：COLLATE x [NUMERIC]
			for p.peek().kind != "eof" && p.peek().text != ")" && p.peek().text != "," {
				if p.isKeyword("COLLATE") {
					p.next()
					rn, err := p.expectIdent()
					if err != nil {
						return nil, err
					}
					col.Collate = rn
				} else if p.isKeyword("NUMERIC") {
					p.next()
					col.Numeric = true
				} else {
					return nil, fmt.Errorf("语法错误：列定义里无法识别的选项 %q", p.peek().text)
				}
			}
			cols = append(cols, col)
			if p.peek().text == "," {
				p.next()
				continue
			}
			break
		}
		if t := p.next(); t.text != ")" {
			return nil, fmt.Errorf("语法错误：期望 )，实际是 %q", t.text)
		}
		return &CreateTableStmt{Table: name, Columns: cols}, nil
	}
	if p.isKeyword("INDEX") {
		p.next()
		idxName, err := p.expectIdent()
		if err != nil {
			return nil, err
		}
		if err := p.expectKeyword("ON"); err != nil {
			return nil, err
		}
		table, err := p.expectIdent()
		if err != nil {
			return nil, err
		}
		if t := p.next(); t.text != "(" {
			return nil, fmt.Errorf("语法错误：期望 (，实际是 %q", t.text)
		}
		column, err := p.expectIdent()
		if err != nil {
			return nil, err
		}
		if t := p.next(); t.text != ")" {
			return nil, fmt.Errorf("语法错误：期望 )，实际是 %q", t.text)
		}
		stmt := &CreateIndexStmt{Index: idxName, Table: table, Column: column}
		for p.peek().kind != "eof" {
			if p.isKeyword("COLLATE") {
				p.next()
				rn, err := p.expectIdent()
				if err != nil {
					return nil, err
				}
				stmt.Collate = rn
			} else if p.isKeyword("NUMERIC") {
				p.next()
				stmt.Numeric = true
			} else {
				return nil, fmt.Errorf("语法错误：索引选项无法识别 %q", p.peek().text)
			}
		}
		return stmt, nil
	}
	return nil, fmt.Errorf("语法错误：CREATE 后只支持 TABLE/INDEX")
}

func (p *parser) parseInsert() (Stmt, error) {
	p.next() // INSERT
	if err := p.expectKeyword("INTO"); err != nil {
		return nil, err
	}
	table, err := p.expectIdent()
	if err != nil {
		return nil, err
	}
	if err := p.expectKeyword("VALUES"); err != nil {
		return nil, err
	}
	if t := p.next(); t.text != "(" {
		return nil, fmt.Errorf("语法错误：期望 (，实际是 %q", t.text)
	}
	var values []string
	for {
		t := p.next()
		switch t.kind {
		case "string":
			values = append(values, t.text)
		case "number":
			values = append(values, t.text)
		default:
			return nil, fmt.Errorf("语法错误：INSERT 值只能是字符串或数字，实际 %q", t.text)
		}
		if p.peek().text == "," {
			p.next()
			continue
		}
		break
	}
	if t := p.next(); t.text != ")" {
		return nil, fmt.Errorf("语法错误：期望 )，实际是 %q", t.text)
	}
	return &InsertStmt{Table: table, Values: values}, nil
}

func (p *parser) parseSelect() (Stmt, error) {
	stmt := &SelectStmt{Limit: 0}
	if p.isKeyword("EXPLAIN") {
		p.next()
		stmt.Explain = true
	}
	p.next() // SELECT
	if p.peek().kind == "star" {
		p.next()
		stmt.Columns = []string{"*"}
	} else if p.isKeyword("COUNT") {
		p.next()
		if t := p.next(); t.text != "(" {
			return nil, fmt.Errorf("语法错误：COUNT 期望 (")
		}
		if p.peek().kind != "star" {
			return nil, fmt.Errorf("只支持 COUNT(*)")
		}
		p.next()
		if t := p.next(); t.text != ")" {
			return nil, fmt.Errorf("语法错误：期望 )")
		}
		stmt.Count = true
		stmt.Columns = []string{"*"}
	} else {
		for {
			name, err := p.expectIdent()
			if err != nil {
				return nil, err
			}
			stmt.Columns = append(stmt.Columns, name)
			if p.peek().text == "," {
				p.next()
				continue
			}
			break
		}
	}
	if err := p.expectKeyword("FROM"); err != nil {
		return nil, err
	}
	table, err := p.expectIdent()
	if err != nil {
		return nil, err
	}
	stmt.Table = table

	for p.peek().kind != "eof" {
		switch {
		case p.isKeyword("WHERE"):
			p.next()
			col, err := p.expectIdent()
			if err != nil {
				return nil, err
			}
			op := p.next()
			var opName string
			if op.text == "=" {
				opName = "="
			} else if op.kind == "ident" && strings.EqualFold(op.text, "LIKE") {
				opName = "LIKE"
			} else {
				return nil, fmt.Errorf("WHERE 只支持 = 和 LIKE，实际 %q", op.text)
			}
			val := p.next()
			if val.kind != "string" && val.kind != "number" {
				return nil, fmt.Errorf("WHERE 缺少比较值")
			}
			stmt.Where = &WhereClause{Column: col, Op: opName, Value: val.text}
			if p.isKeyword("COLLATE") {
				p.next()
				rn, err := p.expectIdent()
				if err != nil {
					return nil, err
				}
				stmt.Where.Collate = rn
			}
			if p.isKeyword("AND") {
				return nil, fmt.Errorf("当前只支持单个 WHERE 条件")
			}
		case p.isKeyword("ORDER"):
			p.next()
			if err := p.expectKeyword("BY"); err != nil {
				return nil, err
			}
			for {
				col, err := p.expectIdent()
				if err != nil {
					return nil, err
				}
				term := OrderTerm{Column: col}
				if p.isKeyword("COLLATE") {
					p.next()
					rn, err := p.expectIdent()
					if err != nil {
						return nil, err
					}
					term.Collate = rn
				}
				if p.isKeyword("NUMERIC") {
					p.next()
					term.Numeric = true
				}
				if p.isKeyword("ASC") {
					p.next()
				} else if p.isKeyword("DESC") {
					p.next()
					term.Desc = true
				}
				stmt.Order = append(stmt.Order, term)
				if p.peek().text == "," {
					p.next()
					continue
				}
				break
			}
		case p.isKeyword("GROUP"):
			p.next()
			if err := p.expectKeyword("BY"); err != nil {
				return nil, err
			}
			col, err := p.expectIdent()
			if err != nil {
				return nil, err
			}
			stmt.GroupCol = col
			if p.isKeyword("COLLATE") {
				p.next()
				rn, err := p.expectIdent()
				if err != nil {
					return nil, err
				}
				// 分组规则挂在一个仅含单列的 OrderTerm 上复用执行器。
				stmt.Order = []OrderTerm{{Column: col, Collate: rn}}
			}
		case p.isKeyword("LIMIT"):
			p.next()
			n := p.next()
			if n.kind != "number" {
				return nil, fmt.Errorf("LIMIT 需要数字")
			}
			v, err := strconv.Atoi(n.text)
			if err != nil {
				return nil, err
			}
			stmt.Limit = v
		default:
			return nil, fmt.Errorf("语法错误：无法识别的子句 %q", p.peek().text)
		}
	}
	return stmt, nil
}

func (p *parser) parseShow() (Stmt, error) {
	p.next() // SHOW
	if p.isKeyword("TABLES") {
		p.next()
		return &ShowTablesStmt{}, nil
	}
	if p.isKeyword("INDEX") || p.isKeyword("INDEXES") {
		p.next()
		if p.isKeyword("FROM") {
			p.next()
			table, err := p.expectIdent()
			if err != nil {
				return nil, err
			}
			return &ShowIndexStmt{Table: table}, nil
		}
		return &ShowIndexStmt{}, nil
	}
	return nil, fmt.Errorf("SHOW 只支持 TABLES / INDEX [FROM table]")
}
