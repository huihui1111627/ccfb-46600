package db

import (
	"fmt"
	"sort"
)

// ResultSet 是查询返回的结构化结果，网页与测试共用。
type ResultSet struct {
	Columns []string
	Rows    [][]string
	// 索引/分组类语句的说明信息。
	Notice string
}

// Exec 执行已解析语句。
func (d *Database) Exec(sql string) (*ResultSet, error) {
	stmt, err := Parse(sql)
	if err != nil {
		return nil, err
	}
	switch s := stmt.(type) {
	case *CreateTableStmt:
		if err := d.CreateTable(s.Table, s.Columns); err != nil {
			return nil, err
		}
		return &ResultSet{Notice: fmt.Sprintf("已创建表 %s（%d 列）", s.Table, len(s.Columns))}, nil
	case *CreateIndexStmt:
		if err := d.CreateIndex(s.Table, s.Index, s.Column, s.Collate, s.Numeric); err != nil {
			return nil, err
		}
		idx := d.tables[s.Table].indexes[s.Index]
		return &ResultSet{Notice: fmt.Sprintf("已创建索引 %s：表 %s 列 %s，规则 %s，numeric=%v，条目 %d",
			s.Index, s.Table, s.Column, idx.Collate, idx.Numeric, len(idx.entries))}, nil
	case *InsertStmt:
		id, err := d.Insert(s.Table, s.Values)
		if err != nil {
			return nil, err
		}
		return &ResultSet{Notice: fmt.Sprintf("已插入，rowID=%d", id)}, nil
	case *ShowTablesStmt:
		return d.showTables(), nil
	case *ShowIndexStmt:
		return d.showIndexes(s.Table)
	case *SelectStmt:
		return d.execSelect(s)
	default:
		return nil, fmt.Errorf("未实现的语句类型")
	}
}

func (d *Database) showTables() *ResultSet {
	rs := &ResultSet{Columns: []string{"table"}}
	names := d.TableNames()
	sort.Strings(names)
	for _, n := range names {
		rs.Rows = append(rs.Rows, []string{n})
	}
	return rs
}

func (d *Database) showIndexes(table string) (*ResultSet, error) {
	rs := &ResultSet{Columns: []string{"table", "index", "column", "collate", "numeric", "entries"}}
	add := func(t *Table) {
		for _, idx := range t.Indexes() {
			rs.Rows = append(rs.Rows, []string{
				t.Name, idx.Name, idx.Column, idx.Collate,
				fmt.Sprintf("%v", idx.Numeric), fmt.Sprintf("%d", len(idx.entries)),
			})
		}
	}
	if table != "" {
		t, err := d.GetTable(table)
		if err != nil {
			return nil, err
		}
		add(t)
		return rs, nil
	}
	names := d.TableNames()
	sort.Strings(names)
	for _, n := range names {
		add(d.tables[n])
	}
	return rs, nil
}

func (d *Database) execSelect(s *SelectStmt) (*ResultSet, error) {
	t, err := d.GetTable(s.Table)
	if err != nil {
		return nil, err
	}

	// 分组聚合。
	if s.GroupCol != "" {
		if _, err := t.columnIndex(s.GroupCol); err != nil {
			return nil, err
		}
		rule := ""
		numeric := false
		if len(s.Order) > 0 {
			rule = s.Order[0].Collate
			numeric = s.Order[0].Numeric
		}
		groups, err := d.GroupBy(s.Table, s.GroupCol, rule, numeric)
		if err != nil {
			return nil, err
		}
		rs := &ResultSet{Columns: []string{s.GroupCol, "count"}}
		if s.Count {
			rs.Columns = []string{s.GroupCol, "count"}
		}
		for _, g := range groups {
			rs.Rows = append(rs.Rows, []string{g.Value, fmt.Sprintf("%d", len(g.RowIDs))})
		}
		return rs, nil
	}

	// 过滤。
	ids := make([]int, len(t.rows))
	for i := range ids {
		ids[i] = i
	}
	var plan string
	if s.Where != nil {
		ci, err := t.columnIndex(s.Where.Column)
		if err != nil {
			return nil, err
		}
		col := t.Columns[ci]
		c, err := d.collator(t, col, s.Where.Collate, false)
		if err != nil {
			return nil, err
		}
		// 前缀 LIKE（形如 'xxx%'）优先走同规则索引取候选，再逐行 StartsWith 终判。
		prefix, isPrefix := prefixOf(s.Where.Op, s.Where.Value)
		if isPrefix {
			if idx := d.PickPrefixIndex(t, s.Where.Column, c.Rule().Name, c.Numeric()); idx != nil {
				cand, err := d.PrefixLookup(s.Table, idx.Name, prefix)
				if err != nil {
					return nil, err
				}
				ids = cand
				plan = fmt.Sprintf("索引范围扫描 %s（规则 %s）→ 候选 %d 行 → 逐行前缀终判",
					idx.Name, idx.Collate, len(cand))
			} else {
				plan = "无匹配索引，全表扫描后逐行前缀判定"
			}
		}
		var filtered []int
		for _, id := range ids {
			val := t.rows[id][ci]
			hit := false
			switch s.Where.Op {
			case "=":
				hit = c.Equivalent(val, s.Where.Value)
			case "LIKE":
				hit = c.Like(val, s.Where.Value)
			}
			if hit {
				filtered = append(filtered, id)
			}
		}
		ids = filtered
		if plan == "" {
			plan = "全表扫描逐行判定"
		}
	}

	// 排序（支持多列，每列可带自己的 COLLATE/NUMERIC）。
	if len(s.Order) > 0 {
		terms := make([]termCollator, 0, len(s.Order))
		for _, term := range s.Order {
			ci, err := t.columnIndex(term.Column)
			if err != nil {
				return nil, err
			}
			c, err := d.collator(t, t.Columns[ci], term.Collate, term.Numeric)
			if err != nil {
				return nil, err
			}
			terms = append(terms, termCollator{colIdx: ci, c: c, desc: term.Desc})
		}
		sort.SliceStable(ids, func(i, j int) bool {
			for _, tc := range terms {
				a := t.rows[ids[i]][tc.colIdx]
				b := t.rows[ids[j]][tc.colIdx]
				cmp := tc.c.Compare(a, b)
				if tc.desc {
					cmp = -cmp
				}
				if cmp != 0 {
					return cmp < 0
				}
			}
			return ids[i] < ids[j]
		})
	}

	if s.Limit > 0 && s.Limit < len(ids) {
		ids = ids[:s.Limit]
	}
	if len(s.Order) > 0 {
		if plan != "" {
			plan += "；"
		}
		plan += "内存排序（逐行规则比较）"
	}
	if plan == "" {
		plan = "全表扫描"
	}

	// 投影。
	colSet := s.Columns
	if len(colSet) == 1 && colSet[0] == "*" {
		colSet = nil
		for _, c := range t.Columns {
			colSet = append(colSet, c.Name)
		}
	}
	idxs := make([]int, len(colSet))
	for i, name := range colSet {
		ci, err := t.columnIndex(name)
		if err != nil {
			return nil, err
		}
		idxs[i] = ci
	}
	rs := &ResultSet{Columns: append([]string(nil), colSet...)}
	if s.Explain {
		rs.Notice = "执行计划：" + plan + fmt.Sprintf("（最终 %d 行）", len(ids))
	}
	if s.Count {
		rs.Columns = []string{"count"}
		rs.Rows = [][]string{{fmt.Sprintf("%d", len(ids))}}
		return rs, nil
	}
	for _, id := range ids {
		row := make([]string, len(idxs))
		for i, ci := range idxs {
			row[i] = t.rows[id][ci]
		}
		rs.Rows = append(rs.Rows, row)
	}
	return rs, nil
}

type termCollator struct {
	colIdx int
	c      interface {
		Compare(a, b string) int
	}
	desc bool
}

// prefixOf 判断操作是否为前缀 LIKE（模式以单个 % 结尾且无其他通配符），
// 返回去掉 % 后的前缀；不满足时 isPrefix=false。
func prefixOf(op, pattern string) (prefix string, isPrefix bool) {
	if op != "LIKE" || len(pattern) == 0 || pattern[len(pattern)-1] != '%' {
		return "", false
	}
	head := pattern[:len(pattern)-1]
	for i := 0; i < len(head); i++ {
		if head[i] == '%' || head[i] == '_' {
			return "", false
		}
	}
	return head, true
}
