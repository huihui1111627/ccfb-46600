package db_test

import (
	"fmt"
	"sort"
	"testing"

	"curlingdb/internal/collate"
	"curlingdb/internal/db"
	"curlingdb/internal/gentest"
)

// TestCrossRuleDifferences 验证同一组数据在不同语言规则下确实产生不同顺序，
// 且差异点与各语言的已知约定一致（需求第 2、4 点）。
func TestCrossRuleDifferences(t *testing.T) {
	_, reg := loadDB(t)
	// 一组专门挑出的对照字符串。
	set := []string{
		"az", "äz", "öz", "az.", "Åz",
		"cz", "ch", "chz", "lz", "ll",
		"muñoz", "munoz", "ß", "ss", "weiss", "weiß",
	}
	// 级别差异：de 下 ä 与 a 一级相同（二级才分），de_phone 下 ä 独立成字母（一级就分）。
	de, _ := reg.Get("de")
	dp, _ := reg.Get("de_phone")
	if _, lvl := collate.New(de, false).CompareDetail("ä", "a"); lvl != collate.Level2 {
		t.Errorf("de: ä/a 应在二级分出, got lvl=%d", lvl)
	}
	if _, lvl := collate.New(dp, false).CompareDetail("ä", "a"); lvl != collate.Level1 {
		t.Errorf("de_phone: ä/a 应在一级分出, got lvl=%d", lvl)
	}

	type expectation struct {
		rules [2]string
		// 这两个串在 ruleA 下的次序与 ruleB 下必须相反。
		a, b string
	}
	cases := []expectation{
		{[2]string{"es_new", "es_old"}, "ch", "cz"}, // ch：两字母 vs 独立字母
		{[2]string{"es_new", "es_old"}, "ll", "lz"}, // ll 同理
		// 瑞典语尾序 å<ä<ö，挪威语尾序 æ<ø<å，取共同出现的 å 与 ä 体现相反次序。
		{[2]string{"sv", "no"}, "å", "ä"},
	}
	for _, tc := range cases {
		ra, _ := reg.Get(tc.rules[0])
		rb, _ := reg.Get(tc.rules[1])
		ca := collate.New(ra, false)
		cb := collate.New(rb, false)
		cmpA := ca.Compare(tc.a, tc.b)
		cmpB := cb.Compare(tc.a, tc.b)
		if cmpA == 0 || cmpB == 0 || cmpA == cmpB {
			t.Errorf("跨规则差异未体现: %q/%q 在 %s 下 cmp=%d，在 %s 下 cmp=%d",
				tc.a, tc.b, tc.rules[0], cmpA, tc.rules[1], cmpB)
		}
	}

	// 全规则下对整组数据排序，要求至少存在若干对规则产出不同顺序。
	orders := map[string][]string{}
	for _, name := range reg.Names() {
		r, _ := reg.Get(name)
		c := collate.New(r, false)
		sorted := append([]string(nil), set...)
		sort.SliceStable(sorted, func(i, j int) bool { return c.Compare(sorted[i], sorted[j]) < 0 })
		orders[name] = sorted
	}
	distinct := map[string]bool{}
	for _, o := range orders {
		distinct[fmt.Sprint(o)] = true
	}
	if len(distinct) < 4 {
		t.Errorf("规则间排序结果区分度不足，只有 %d 种顺序", len(distinct))
	}
}

// TestIndexRebuildNoLostRows 复现“系统升级后索引少了几个人”：
// 同一批数据，先建表后建索引、与先建索引后插数据，以及删索引重建，
// 三种路径的条目数与查询结果必须完全一致。
func TestIndexRebuildNoLostRows(t *testing.T) {
	_, reg := loadDB(t)
	corpus := gentest.Generate(77, 3)

	mk := func() *db.Database { return db.New(reg) }

	// 路径 A：先插数据，再建索引。
	a := mk()
	a.Exec("CREATE TABLE p (id INT, name TEXT COLLATE de)")
	for i, s := range corpus.Strings {
		a.Exec(fmt.Sprintf("INSERT INTO p VALUES (%d, '%s')", i, escape(s)))
	}
	a.Exec("CREATE INDEX ix_a ON p (name) COLLATE de_phone")

	// 路径 B：先建索引，再插数据。
	b := mk()
	b.Exec("CREATE TABLE p (id INT, name TEXT COLLATE de)")
	b.Exec("CREATE INDEX ix_b ON p (name) COLLATE de_phone")
	for i, s := range corpus.Strings {
		b.Exec(fmt.Sprintf("INSERT INTO p VALUES (%d, '%s')", i, escape(s)))
	}

	// 路径 C：A 的基础上“升级规则”——删掉旧索引，按新规则重建。
	c := mk()
	c.Exec("CREATE TABLE p (id INT, name TEXT COLLATE de)")
	for i, s := range corpus.Strings {
		c.Exec(fmt.Sprintf("INSERT INTO p VALUES (%d, '%s')", i, escape(s)))
	}
	c.Exec("CREATE INDEX ix_old ON p (name) COLLATE de")
	c.DropIndex("p", "ix_old")
	c.Exec("CREATE INDEX ix_new ON p (name) COLLATE de_phone")

	for _, prefix := range corpus.Prefixes {
		ra, err := a.PrefixLookup("p", "ix_a", prefix)
		if err != nil {
			t.Fatal(err)
		}
		rb, err := b.PrefixLookup("p", "ix_b", prefix)
		if err != nil {
			t.Fatal(err)
		}
		rc, err := c.PrefixLookup("p", "ix_new", prefix)
		if err != nil {
			t.Fatal(err)
		}
		if !sameIDSet(ra, rb) || !sameIDSet(ra, rc) {
			t.Fatalf("前缀 %q 三条建索引路径结果不一致: %d/%d/%d", prefix, len(ra), len(rb), len(rc))
		}
	}

	// 条目数必须等于行数。
	for _, tc := range []struct {
		db  *db.Database
		idx string
	}{{a, "ix_a"}, {b, "ix_b"}, {c, "ix_new"}} {
		tbl, _ := tc.db.GetTable("p")
		var entries int
		for _, idx := range tbl.Indexes() {
			if idx.Name == tc.idx {
				entries = idx.EntryCount()
			}
		}
		if entries != len(corpus.Strings) {
			t.Fatalf("索引 %s 条目 %d != 行数 %d", tc.idx, entries, len(corpus.Strings))
		}
	}
}

// TestLikePatterns 覆盖 % 与 _ 通配模式，结果与逐行 Like 自比对及前缀退化一致。
func TestLikePatterns(t *testing.T) {
	_, reg := loadDB(t)
	r, _ := reg.Get("ci")
	c := collate.New(r, false)
	data := []string{"Andersson", "andersen", "ÄNDERSSON", "Björk", "bjork", "and"}
	// 具体断言。
	check := func(pattern string, want []bool) {
		got := make([]bool, len(data))
		for i, s := range data {
			got[i] = c.Like(s, pattern)
		}
		if len(got) != len(want) {
			t.Fatalf("内部错误")
		}
		for i := range got {
			if got[i] != want[i] {
				t.Errorf("Like(%q, %q) = %v，期望 %v", data[i], pattern, got, want)
			}
		}
	}
	check("and%", []bool{true, true, true, false, false, true})
	check("%son", []bool{true, false, true, false, false, false})
	// "and" 也满足 a_d%：三个有效字符 a,n,d 后模式的 % 匹配空序列。
	check("a_d%", []bool{true, true, true, false, false, true})
	check("bj_rk", []bool{false, false, false, true, true, false})
	check("ANDER%", []bool{true, true, true, false, false, false}) // 忽略大小写
}
