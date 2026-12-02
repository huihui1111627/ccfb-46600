package db

import (
	"bytes"
	"fmt"
	"sort"

	"curlingdb/internal/collate"
)

// CreateIndex 在文本列上建排序键索引。rule 为空时沿用列规则。
func (d *Database) CreateIndex(table, indexName, column, rule string, numeric bool) error {
	t, err := d.GetTable(table)
	if err != nil {
		return err
	}
	if _, ok := t.indexes[indexName]; ok {
		return fmt.Errorf("索引 %s 已存在", indexName)
	}
	ci, err := t.columnIndex(column)
	if err != nil {
		return err
	}
	col := t.Columns[ci]
	if col.Type != TextType {
		return fmt.Errorf("只有文本列可以建排序规则索引，列 %s 是整数列", column)
	}
	c, err := d.collator(t, col, rule, numeric)
	if err != nil {
		return err
	}
	idx := &Index{
		Name:    indexName,
		Table:   table,
		Column:  column,
		Collate: c.Rule().Name,
		Numeric: c.Numeric(),
	}
	for rowID, row := range t.rows {
		if err := d.addToIndex(t, idx, rowID, row); err != nil {
			return err
		}
	}
	t.indexes[indexName] = idx
	return nil
}

func (d *Database) addToIndex(t *Table, idx *Index, rowID int, row []string) error {
	ci := t.colIdx[idx.Column]
	col := t.Columns[ci]
	c, err := d.collator(t, col, idx.Collate, idx.Numeric)
	if err != nil {
		return err
	}
	key := c.SortKey(row[ci])
	idx.entries = append(idx.entries, indexEntry{key: key, rowID: rowID})
	// 保持按 (key, rowID) 有序，等价于一棵排序键 B 树的叶节点。
	sort.SliceStable(idx.entries, func(i, j int) bool {
		cmp := bytes.Compare(idx.entries[i].key, idx.entries[j].key)
		if cmp != 0 {
			return cmp < 0
		}
		return idx.entries[i].rowID < idx.entries[j].rowID
	})
	return nil
}

// PickPrefixIndex 在表上寻找可用于某列前缀查询的索引：
// 列相同、规则名相同、numeric 开关与传入 collator 一致即匹配。
// 返回 nil 表示没有可用索引，调用方应退化为全表扫描。
func (d *Database) PickPrefixIndex(t *Table, column, ruleName string, numeric bool) *Index {
	for _, idx := range t.indexes {
		if idx.Column == column && idx.Collate == ruleName && idx.Numeric == numeric {
			return idx
		}
	}
	return nil
}

// Indexes 返回表上的全部索引。
func (t *Table) Indexes() []*Index {
	out := make([]*Index, 0, len(t.indexes))
	for _, idx := range t.indexes {
		out = append(out, idx)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// EntryCount 返回索引条目数（应等于表行数）。
func (ix *Index) EntryCount() int { return len(ix.entries) }

// DropIndex 删除索引，模拟“系统升级后按新规则重建索引”的场景。
func (d *Database) DropIndex(table, indexName string) error {
	t, err := d.GetTable(table)
	if err != nil {
		return err
	}
	if _, ok := t.indexes[indexName]; !ok {
		return fmt.Errorf("索引 %s 不存在", indexName)
	}
	delete(t.indexes, indexName)
	return nil
}

// indexCollator 取索引对应的 Collator。
func (d *Database) indexCollator(t *Table, idx *Index) (*collate.Collator, error) {
	col := t.Columns[t.colIdx[idx.Column]]
	return d.collator(t, col, idx.Collate, idx.Numeric)
}

// PrefixLookup 走索引做前缀查询：先按键区间取候选，再按同一规则逐行 StartsWith 过滤。
// 返回行号列表（按索引顺序）。区间为空（纯可忽略前缀）时退化为全表过滤。
func (d *Database) PrefixLookup(table, indexName, prefix string) ([]int, error) {
	t, err := d.GetTable(table)
	if err != nil {
		return nil, err
	}
	idx, ok := t.indexes[indexName]
	if !ok {
		return nil, fmt.Errorf("索引 %s 不存在", indexName)
	}
	c, err := d.indexCollator(t, idx)
	if err != nil {
		return nil, err
	}
	colIdx := t.colIdx[idx.Column]
	lower, upper := c.PrefixKeyRange(prefix)

	var candidates []int
	if lower == nil && upper == nil {
		for rowID := range t.rows {
			candidates = append(candidates, rowID)
		}
	} else {
		lo := sort.Search(len(idx.entries), func(i int) bool {
			return bytes.Compare(idx.entries[i].key, lower) >= 0
		})
		hi := lo
		if upper != nil {
			hi = sort.Search(len(idx.entries), func(i int) bool {
				return bytes.Compare(idx.entries[i].key, upper) >= 0
			})
		}
		for _, e := range idx.entries[lo:hi] {
			candidates = append(candidates, e.rowID)
		}
	}

	// 最终判定与暴力路径共用 StartsWith，索引只负责缩小候选集。
	var out []int
	for _, rowID := range candidates {
		if c.StartsWith(t.rows[rowID][colIdx], prefix) {
			out = append(out, rowID)
		}
	}
	return out, nil
}

// OrderBy 按指定列的排序规则稳定排序，返回行号序列。可选用与列默认不同的规则。
func (d *Database) OrderBy(table, column, rule string, numeric bool, desc bool) ([]int, error) {
	return d.orderByLevel(table, column, rule, numeric, desc, 0)
}

// OrderByLevel 与 OrderBy 相同，但只比较 maxLevel 及以下级别（1..3）。
func (d *Database) OrderByLevel(table, column, rule string, numeric bool, maxLevel int) ([]int, error) {
	return d.orderByLevel(table, column, rule, numeric, false, maxLevel)
}

func (d *Database) orderByLevel(table, column, rule string, numeric, desc bool, maxLevel int) ([]int, error) {
	t, err := d.GetTable(table)
	if err != nil {
		return nil, err
	}
	ci, err := t.columnIndex(column)
	if err != nil {
		return nil, err
	}
	c, err := d.collator(t, t.Columns[ci], rule, numeric)
	if err != nil {
		return nil, err
	}
	if maxLevel > 0 {
		c = c.WithMaxLevel(maxLevel)
	}
	ids := make([]int, len(t.rows))
	for i := range ids {
		ids[i] = i
	}
	sort.SliceStable(ids, func(i, j int) bool {
		a := t.rows[ids[i]][ci]
		b := t.rows[ids[j]][ci]
		cmp := c.Compare(a, b)
		if desc {
			cmp = -cmp
		}
		if cmp != 0 {
			return cmp < 0
		}
		return ids[i] < ids[j]
	})
	return ids, nil
}

// GroupBy 按规则把排序相等的值分到同一组，返回每组代表行号与组内行号。
func (d *Database) GroupBy(table, column, rule string, numeric bool) ([]Group, error) {
	return d.groupByLevel(table, column, rule, numeric, 0)
}

// GroupByLevel 与 GroupBy 相同，但只比较 maxLevel 及以下级别。
func (d *Database) GroupByLevel(table, column, rule string, numeric bool, maxLevel int) ([]Group, error) {
	return d.groupByLevel(table, column, rule, numeric, maxLevel)
}

func (d *Database) groupByLevel(table, column, rule string, numeric bool, maxLevel int) ([]Group, error) {
	t, err := d.GetTable(table)
	if err != nil {
		return nil, err
	}
	ci, err := t.columnIndex(column)
	if err != nil {
		return nil, err
	}
	c, err := d.collator(t, t.Columns[ci], rule, numeric)
	if err != nil {
		return nil, err
	}
	if maxLevel > 0 {
		c = c.WithMaxLevel(maxLevel)
	}
	ids := make([]int, len(t.rows))
	for i := range ids {
		ids[i] = i
	}
	sort.SliceStable(ids, func(i, j int) bool {
		return c.Compare(t.rows[ids[i]][ci], t.rows[ids[j]][ci]) < 0
	})
	var groups []Group
	for _, rowID := range ids {
		val := t.rows[rowID][ci]
		if len(groups) == 0 || c.Compare(groups[len(groups)-1].Value, val) != 0 {
			groups = append(groups, Group{Value: val, RowIDs: []int{rowID}})
		} else {
			groups[len(groups)-1].RowIDs = append(groups[len(groups)-1].RowIDs, rowID)
		}
	}
	return groups, nil
}

// Group 是分组结果。
type Group struct {
	Value  string
	RowIDs []int
}

// Row 取行内容。
func (t *Table) Row(id int) []string {
	return append([]string(nil), t.rows[id]...)
}
