package db_test

import (
	"bytes"
	"fmt"
	"path/filepath"
	"sort"
	"testing"

	"curlingdb/internal/collate"
	"curlingdb/internal/db"
	"curlingdb/internal/gentest"
)

func loadDB(t *testing.T) (*db.Database, *collate.Registry) {
	t.Helper()
	reg, err := collate.LoadDir(filepath.Join("..", "..", "config", "rules"))
	if err != nil {
		t.Fatalf("加载规则失败: %v", err)
	}
	return db.New(reg), reg
}

// ---- 暴力参照实现：不经过任何索引/排序键，只调用 Collator 的逐行比较 ----

// bruteSort 暴力逐行比较的参照排序（稳定，平局按原行号）。
func bruteSort(values []string, c *collate.Collator, maxLevel int) []int {
	ids := make([]int, len(values))
	for i := range ids {
		ids[i] = i
	}
	sort.SliceStable(ids, func(i, j int) bool {
		cmp := c.CompareTruncated(values[ids[i]], values[ids[j]], maxLevel)
		if cmp != 0 {
			return cmp < 0
		}
		return ids[i] < ids[j]
	})
	return ids
}

// bruteFullSort 全级别暴力排序，用于对照数据库 OrderBy。
func bruteFullSort(values []string, c *collate.Collator) []int {
	ids := make([]int, len(values))
	for i := range ids {
		ids[i] = i
	}
	sort.SliceStable(ids, func(i, j int) bool {
		cmp := c.Compare(values[ids[i]], values[ids[j]])
		if cmp != 0 {
			return cmp < 0
		}
		return ids[i] < ids[j]
	})
	return ids
}

// bruteGroup 暴力分组：先排序再按截断等价切组。
func bruteGroup(values []string, c *collate.Collator, maxLevel int) [][]int {
	order := bruteSort(values, c, maxLevel)
	var groups [][]int
	var cur []int
	for _, id := range order {
		if len(cur) == 0 || c.CompareTruncated(values[cur[0]], values[id], maxLevel) == 0 {
			cur = append(cur, id)
		} else {
			groups = append(groups, cur)
			cur = []int{id}
		}
	}
	if len(cur) > 0 {
		groups = append(groups, cur)
	}
	return groups
}

// bruteFullGroup 全级别暴力分组，对照数据库 GroupBy。
func bruteFullGroup(values []string, c *collate.Collator) [][]int {
	order := bruteFullSort(values, c)
	var groups [][]int
	var cur []int
	for _, id := range order {
		if len(cur) == 0 || c.Compare(values[cur[0]], values[id]) == 0 {
			cur = append(cur, id)
		} else {
			groups = append(groups, cur)
			cur = []int{id}
		}
	}
	if len(cur) > 0 {
		groups = append(groups, cur)
	}
	return groups
}

// brutePrefix 暴力全表扫描前缀命中。
func brutePrefix(values []string, c *collate.Collator, prefix string) []int {
	var ids []int
	for id, v := range values {
		if c.StartsWith(v, prefix) {
			ids = append(ids, id)
		}
	}
	return ids
}

func sameIDSet(a, b []int) bool {
	ca := append([]int(nil), a...)
	cb := append([]int(nil), b...)
	sort.Ints(ca)
	sort.Ints(cb)
	return sameOrdered(ca, cb)
}

func sameOrdered(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func sameGroups(a, b [][]int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		sa := append([]int(nil), a[i]...)
		sb := append([]int(nil), b[i]...)
		sort.Ints(sa)
		sort.Ints(sb)
		if !sameOrdered(sa, sb) {
			return false
		}
	}
	return true
}

// TestCrossValidation 是验收主测试：固定种子语料，全规则 × 全级别 × 索引/排序/分组/前缀，
// 全部与逐行暴力比较对照。
func TestCrossValidation(t *testing.T) {
	d, reg := loadDB(t)
	corpus := gentest.Generate(20261203, 4)
	t.Logf("语料: %s", corpus.Describe())

	if _, err := d.Exec("CREATE TABLE athletes (id INT, name TEXT COLLATE base)"); err != nil {
		t.Fatal(err)
	}
	for i, s := range corpus.Strings {
		if _, err := d.Exec(fmt.Sprintf("INSERT INTO athletes VALUES (%d, '%s')", i, escape(s))); err != nil {
			t.Fatalf("插入第 %d 行失败: %v", i, err)
		}
	}
	tbl, err := d.GetTable("athletes")
	if err != nil {
		t.Fatal(err)
	}
	if tbl.RowCount() != len(corpus.Strings) {
		t.Fatalf("行数 = %d, 期望 %d", tbl.RowCount(), len(corpus.Strings))
	}

	values := corpus.Strings
	for _, ruleName := range reg.Names() {
		rule, err := reg.Get(ruleName)
		if err != nil {
			t.Fatal(err)
		}
		for _, numeric := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/numeric=%v", ruleName, numeric), func(t *testing.T) {
				c := collate.New(rule, numeric)
				idxName := fmt.Sprintf("idx_%s_%v", ruleName, numeric)
				numSQL := ""
				if numeric {
					numSQL = " NUMERIC"
				}
				if _, err := d.Exec(fmt.Sprintf("CREATE INDEX %s ON athletes (name) COLLATE %s%s",
					idxName, ruleName, numSQL)); err != nil {
					t.Fatalf("建索引失败: %v", err)
				}

				// 1. 全语料两两对照：排序键字节序方向必须与 Compare 完全一致。
				for i := 0; i < len(values); i++ {
					for j := i + 1; j < len(values); j++ {
						cmp := c.Compare(values[i], values[j])
						kc := bytes.Compare(c.SortKey(values[i]), c.SortKey(values[j]))
						if cmp != kc {
							t.Fatalf("排序键与 Compare 方向不一致: %q vs %q cmp=%d keycmp=%d",
								values[i], values[j], cmp, kc)
						}
					}
				}

				// 2. 数据库 OrderBy（真正走 Collator 的数据库排序路径）对照全级别暴力排序。
				dbOrder, err := d.OrderBy("athletes", "name", ruleName, numeric, false)
				if err != nil {
					t.Fatalf("OrderBy 失败: %v", err)
				}
				if !sameOrdered(bruteFullSort(values, c), dbOrder) {
					t.Fatalf("OrderBy 与暴力排序结果不一致")
				}

				// 3. 数据库 GroupBy 对照全级别暴力分组。
				dbGroups, err := d.GroupBy("athletes", "name", ruleName, numeric)
				if err != nil {
					t.Fatalf("GroupBy 失败: %v", err)
				}
				dbGroupIDs := make([][]int, len(dbGroups))
				for i, g := range dbGroups {
					dbGroupIDs[i] = g.RowIDs
				}
				if !sameGroups(bruteFullGroup(values, c), dbGroupIDs) {
					t.Fatalf("GroupBy 与暴力分组结果不一致")
				}

				// 4. 每个启用级别：数据库按级排序/分组（WithMaxLevel 视图，
				//    与网页“差在哪一级”同一入口）对照逐行暴力结果。
				for lvl := 1; lvl <= rule.MaxLevel; lvl++ {
					dbLevelOrder, err := d.OrderByLevel("athletes", "name", ruleName, numeric, lvl)
					if err != nil {
						t.Fatalf("OrderByLevel L%d 失败: %v", lvl, err)
					}
					if !sameOrdered(bruteSort(values, c, lvl), dbLevelOrder) {
						t.Fatalf("L%d 数据库排序与暴力结果不一致", lvl)
					}
					dbLevelGroups, err := d.GroupByLevel("athletes", "name", ruleName, numeric, lvl)
					if err != nil {
						t.Fatalf("GroupByLevel L%d 失败: %v", lvl, err)
					}
					gotGroupIDs := make([][]int, len(dbLevelGroups))
					for i, g := range dbLevelGroups {
						gotGroupIDs[i] = g.RowIDs
					}
					if !sameGroups(bruteGroup(values, c, lvl), gotGroupIDs) {
						t.Fatalf("L%d 数据库分组与暴力结果不一致", lvl)
					}
				}

				// 5. 前缀查询：索引路径与全表 StartsWith 扫描逐条对照，
				//    并验证所有命中项都落在键区间内。
				for _, prefix := range corpus.Prefixes {
					got, err := d.PrefixLookup("athletes", idxName, prefix)
					if err != nil {
						t.Fatalf("索引前缀查询失败: %v", err)
					}
					want := brutePrefix(values, c, prefix)
					if !sameIDSet(got, want) {
						t.Fatalf("前缀 %q: 索引命中 %d 行，暴力命中 %d 行，集合不一致",
							prefix, len(got), len(want))
					}
					if !rangeCovers(c, values, want, prefix) {
						t.Fatalf("前缀 %q: 存在命中项落在排序键区间之外", prefix)
					}
				}

				// 6. LIKE：前缀形态必须与 StartsWith 集合一致；含 _ 的模式用独立小用例。
				for _, prefix := range corpus.Prefixes {
					pattern := prefix + "%"
					var likeHits []int
					for id, v := range values {
						if c.Like(v, pattern) {
							likeHits = append(likeHits, id)
						}
					}
					if !sameIDSet(likeHits, brutePrefix(values, c, prefix)) {
						t.Fatalf("LIKE %q 与前缀扫描结果不一致", pattern)
					}
				}
			})
		}
	}
}

// rangeCovers 验证每个暴力命中项的排序键都落在前缀键区间内。
func rangeCovers(c *collate.Collator, values []string, hits []int, prefix string) bool {
	lower, upper := c.PrefixKeyRange(prefix)
	if lower == nil && upper == nil {
		return true
	}
	for _, id := range hits {
		k := c.SortKey(values[id])
		if bytes.Compare(k, lower) < 0 {
			return false
		}
		if upper != nil && bytes.Compare(k, upper) >= 0 {
			return false
		}
	}
	return true
}

func escape(s string) string {
	out := make([]rune, 0, len(s))
	for _, r := range s {
		if r == '\'' {
			out = append(out, '\\')
		}
		out = append(out, r)
	}
	return string(out)
}
