// Package db 是一个教学型内存小数据库，把 collate 排序规则接到列定义、
// 索引、排序、分组和模式匹配上，附带最小 SQL 方言。
package db

import (
	"fmt"

	"curlingdb/internal/collate"
)

// ColumnType 列数据类型。
type ColumnType int

const (
	TextType ColumnType = iota
	IntType
)

// Column 是一张表的列定义。
type Column struct {
	Name    string
	Type    ColumnType
	Collate string // 文本列默认排序规则，空串表示建表时未指定
	Numeric bool   // 该列是否开启数字按数值大小排
}

// Index 是建立在单个文本列上的排序键索引。
type Index struct {
	Name    string
	Table   string
	Column  string
	Collate string // 建索引时可指定与列默认不同的规则
	Numeric bool
	entries []indexEntry
}

type indexEntry struct {
	key   []byte
	rowID int
}

// Table 是内存表。
type Table struct {
	Name    string
	Columns []*Column
	colIdx  map[string]int
	rows    [][]string // 全部以字符串存储，整数列只做字面量比较
	nextID  int
	indexes map[string]*Index
}

// Database 持有表与规则注册表。
type Database struct {
	registry *collate.Registry
	tables   map[string]*Table
}

// New 创建空数据库。
func New(reg *collate.Registry) *Database {
	return &Database{registry: reg, tables: map[string]*Table{}}
}

// Registry 返回规则注册表。
func (d *Database) Registry() *collate.Registry { return d.registry }

// CreateTable 建表。
func (d *Database) CreateTable(name string, cols []*Column) error {
	if _, ok := d.tables[name]; ok {
		return fmt.Errorf("表 %s 已存在", name)
	}
	if len(cols) == 0 {
		return fmt.Errorf("表 %s 至少需要一列", name)
	}
	t := &Table{
		Name:    name,
		Columns: cols,
		colIdx:  map[string]int{},
		indexes: map[string]*Index{},
	}
	for i, c := range cols {
		if _, dup := t.colIdx[c.Name]; dup {
			return fmt.Errorf("表 %s 的列 %s 重复", name, c.Name)
		}
		t.colIdx[c.Name] = i
		if c.Type == TextType && c.Collate != "" {
			if _, err := d.registry.Get(c.Collate); err != nil {
				return err
			}
		}
	}
	d.tables[name] = t
	return nil
}

// GetTable 按名取表。
func (d *Database) GetTable(name string) (*Table, error) {
	t, ok := d.tables[name]
	if !ok {
		return nil, fmt.Errorf("表 %s 不存在", name)
	}
	return t, nil
}

// TableNames 返回全部表名。
func (d *Database) TableNames() []string {
	names := make([]string, 0, len(d.tables))
	for n := range d.tables {
		names = append(names, n)
	}
	return names
}

func (t *Table) columnIndex(name string) (int, error) {
	i, ok := t.colIdx[name]
	if !ok {
		return 0, fmt.Errorf("表 %s 没有列 %s", t.Name, name)
	}
	return i, nil
}

// collator 取某列在指定规则下的 Collator；rule 为空时用列默认规则。
func (d *Database) collator(t *Table, col *Column, rule string, numeric bool) (*collate.Collator, error) {
	rn := rule
	if rn == "" {
		rn = col.Collate
	}
	if rn == "" {
		return nil, fmt.Errorf("列 %s 没有排序规则，无法比较文本", col.Name)
	}
	r, err := d.registry.Get(rn)
	if err != nil {
		return nil, err
	}
	return collate.New(r, numeric || col.Numeric), nil
}

// Insert 插入一行，值按列顺序给出，并维护全部索引。
func (d *Database) Insert(table string, values []string) (int, error) {
	t, err := d.GetTable(table)
	if err != nil {
		return 0, err
	}
	if len(values) != len(t.Columns) {
		return 0, fmt.Errorf("表 %s 需要 %d 个值，实际给了 %d 个", t.Name, len(t.Columns), len(values))
	}
	rowID := t.nextID
	t.nextID++
	row := append([]string(nil), values...)
	t.rows = append(t.rows, row)
	for _, idx := range t.indexes {
		if err := d.addToIndex(t, idx, rowID, row); err != nil {
			return 0, err
		}
	}
	return rowID, nil
}

// Rows 返回全部行的副本。
func (t *Table) Rows() [][]string {
	out := make([][]string, len(t.rows))
	for i, r := range t.rows {
		out[i] = append([]string(nil), r...)
	}
	return out
}

// RowCount 返回行数。
func (t *Table) RowCount() int { return len(t.rows) }
