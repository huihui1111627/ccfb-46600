package collate_test

import (
	"path/filepath"
	"testing"

	"curlingdb/internal/collate"
)

func loadRules(t *testing.T) *collate.Registry {
	t.Helper()
	reg, err := collate.LoadDir(filepath.Join("..", "..", "config", "rules"))
	if err != nil {
		t.Fatalf("加载规则失败: %v", err)
	}
	return reg
}

func col(t *testing.T, reg *collate.Registry, name string) *collate.Collator {
	t.Helper()
	r, err := reg.Get(name)
	if err != nil {
		t.Fatalf("取规则 %s 失败: %v", name, err)
	}
	return collate.New(r, false)
}

func TestRuleLoading(t *testing.T) {
	reg := loadRules(t)
	want := []string{"base", "ci", "cs", "de", "de_phone", "es_new", "es_old", "fr", "ja", "no", "sv", "zh"}
	got := reg.Names()
	if len(got) != len(want) {
		t.Fatalf("规则数量 = %d, 期望 %d (%v)", len(got), len(want), got)
	}
	for i, n := range want {
		if got[i] != n {
			t.Fatalf("规则名顺序错误: %v", got)
		}
	}
}

func TestBaseCollation(t *testing.T) {
	c := col(t, loadRules(t), "base")
	cases := []struct {
		a, b string
		want int
		lvl  int
	}{
		{"abc", "abd", -1, collate.Level1}, // 一级字母差异
		{"abc", "ABC", -1, collate.Level3}, // 仅大小写差异
		{"abc", "àbc", -1, collate.Level2}, // 仅附加符号差异
		{"äbc", "adc", -1, collate.Level1}, // ä 与 a 同组，二级差异后继续比下一个一级
		{"abc", "abc", 0, collate.LevelEqual},
		{"resume", "résumé", -1, collate.Level2},
		{"Strauss", "Strauß", 1, collate.Level1}, // ß 是 s 组的单字母，Strauss 多一个 s 的一级权重
	}
	for _, tc := range cases {
		got, lvl := c.CompareDetail(tc.a, tc.b)
		if got != tc.want || lvl != tc.lvl {
			t.Errorf("CompareDetail(%q,%q) = (%d,%d), 期望 (%d,%d)", tc.a, tc.b, got, lvl, tc.want, tc.lvl)
		}
	}
}

func TestGermanUmlautReordering(t *testing.T) {
	reg := loadRules(t)
	de := col(t, reg, "de")
	dp := col(t, reg, "de_phone")
	// 标准德语：ä 是 a 的变体，与 a 一级相同，差异在二级。
	if cmp, lvl := de.CompareDetail("az", "äz"); cmp >= 0 || lvl != collate.Level2 {
		t.Errorf("de: az 与 äz 应在二级分出且 az 在前, got cmp=%d lvl=%d", cmp, lvl)
	}
	// 电话簿规则：ä 独立成字母排在 z 之后，所以 az < äz 在一级就分出。
	if cmp, lvl := dp.CompareDetail("az", "äz"); cmp >= 0 || lvl != collate.Level1 {
		t.Errorf("de_phone: ä 应排在 z 之后（一级差异）, got cmp=%d lvl=%d", cmp, lvl)
	}
	// 电话簿：ß 展开成 ss，Strauss 与 Strauß 排序相等。
	if !dp.Equivalent("Strauss", "Strauß") {
		t.Errorf("de_phone: Strauss 与 Strauß 应相等")
	}
	if dp.Compare("Strasse", "Straße") != 0 {
		t.Errorf("de_phone: Strasse 与 Straße 应相等")
	}
}

func TestScandinavianOrder(t *testing.T) {
	reg := loadRules(t)
	sv := col(t, reg, "sv")
	no := col(t, reg, "no")
	// 瑞典语：å < ä < ö，且都在 z 后。
	if sv.Compare("z", "å") >= 0 || sv.Compare("å", "ä") >= 0 || sv.Compare("ä", "ö") >= 0 {
		t.Errorf("sv 顺序错误，应为 z < å < ä < ö")
	}
	// 挪威语：æ < ø < å，且都在 z 后。
	if no.Compare("z", "æ") >= 0 || no.Compare("æ", "ø") >= 0 || no.Compare("ø", "å") >= 0 {
		t.Errorf("no 顺序错误，应为 z < æ < ø < å")
	}
	// 同一对 ä/ø 在两套规则下顺序不同（跨规则差异）。
	if sv.Compare("ä", "ö") >= 0 {
		t.Errorf("sv: ä < ö")
	}
	if no.Compare("ø", "å") >= 0 {
		t.Errorf("no: ø < å")
	}
	// 瑞典语 w 是 v 的变体：一级相同，二级不同。
	cmp, lvl := sv.CompareDetail("w", "v")
	if lvl != collate.Level2 || cmp == 0 {
		t.Errorf("sv: w 与 v 应在二级分出, got cmp=%d lvl=%d", cmp, lvl)
	}
	// 一级相等意味着忽略大小写/附加符号的查询里 w 能命中 v 前缀。
	if _, lvl2 := sv.CompareDetail("wa", "va"); lvl2 != collate.Level2 {
		t.Errorf("sv: wa 与 va 一级应相同, lvl=%d", lvl2)
	}
}

func TestSpanishOldNew(t *testing.T) {
	reg := loadRules(t)
	old := col(t, reg, "es_old")
	new := col(t, reg, "es_new")
	// 旧规则：ch 是独立字母排在 c 之后，所以 ch 在 cz 之后。
	if old.Compare("cz", "ch") >= 0 {
		t.Errorf("es_old: ch 应在 cz 之后")
	}
	// 新规则：ch 按两个普通字母，c+h 在 c+z 之前。
	if new.Compare("ch", "cz") >= 0 {
		t.Errorf("es_new: ch 应在 cz 之前")
	}
	// 旧规则 ll 同理。
	if old.Compare("lz", "ll") >= 0 {
		t.Errorf("es_old: ll 应在 lz 之后")
	}
	if new.Compare("ll", "lz") >= 0 {
		t.Errorf("es_new: ll 应在 lz 之前")
	}
	// ñ 在两套规则里都独立排在 n 之后、o 之前。
	if old.Compare("nz", "ña") >= 0 || old.Compare("ña", "oz") >= 0 {
		t.Errorf("es_old: n < ñ < o 不成立")
	}
}

func TestCzech(t *testing.T) {
	c := col(t, loadRules(t), "cs")
	if c.Compare("hz", "ch") >= 0 {
		t.Errorf("cs: ch 收缩应在 h 之后")
	}
	if c.Compare("z", "č") >= 0 {
		t.Errorf("cs: č 应在 z 之后")
	}
}

func TestFrenchBackward(t *testing.T) {
	c := col(t, loadRules(t), "fr")
	// 一级相等，差异在二级。前向比较时 cote 第一个无重音 < côté；
	// 法语二级反向：比较的是最后一个差异符号。
	// cote  vs coté：末尾 e(无) vs é → cote 在前
	if c.Compare("cote", "coté") >= 0 {
		t.Errorf("fr: cote < coté")
	}
	// côte vs coté：反向比较先看位置 4，coté 末尾 é 有重音而 côte 的 e 无重音 → côte 在前。
	if c.Compare("côte", "coté") >= 0 {
		t.Errorf("fr(反向二级): côte 应在 coté 之前")
	}
}

func TestCaseInsensitive(t *testing.T) {
	c := col(t, loadRules(t), "ci")
	if !c.Equivalent("ABC", "abc") {
		t.Errorf("ci: ABC 与 abc 应相等")
	}
	if !c.Equivalent("Äbc", "abc") {
		t.Errorf("ci: Äbc 与 abc 应相等（忽略附加符号）")
	}
	if c.Compare("abc", "abd") >= 0 {
		t.Errorf("ci: 一级差异仍要生效")
	}
}

func TestNumeric(t *testing.T) {
	reg := loadRules(t)
	r, _ := reg.Get("base")
	plain := collate.New(r, false)
	num := collate.New(r, true)
	// 关闭数值排序：按字符，"10" 的 1 与 "2" 各自一级，"10" < "2"。
	if plain.Compare("第10局", "第2局") >= 0 {
		t.Errorf("普通排序: 第10局 应在 第2局 之前")
	}
	// 开启数值排序：2 < 10。
	if num.Compare("第2局", "第10局") >= 0 {
		t.Errorf("数值排序: 第2局 应在 第10局 之前")
	}
	if num.Compare("第2局", "第10局") >= 0 || num.Compare("第9局", "第10局") >= 0 {
		t.Errorf("数值排序顺序错误")
	}
}

func TestJapaneseChinese(t *testing.T) {
	reg := loadRules(t)
	ja := col(t, reg, "ja")
	zh := col(t, reg, "zh")
	// 平假名五十音顺序。
	if ja.Compare("あき", "あこ") >= 0 {
		t.Errorf("ja: あき < あこ")
	}
	// 片假名是平假名的二级变体：一级相同，二级不同。
	if cmp, lvl := ja.CompareDetail("か", "カ"); lvl != collate.Level2 || cmp == 0 {
		t.Errorf("ja: か vs カ 应在二级分出, got (%d,%d)", cmp, lvl)
	}
	// 跨规则：山/川 在日语表与中文拼音表中顺序相反。
	// ja 表汉字组里 山 在 川 之前；zh 拼音 chuan < shan，川在山之前。
	if ja.Compare("山", "川") >= 0 {
		t.Errorf("ja: 山 应在 川 之前")
	}
	if zh.Compare("川", "山") >= 0 {
		t.Errorf("zh: 川(chuān) 应在 山(shān) 之前")
	}
}

func TestSortKeyMatchesCompare(t *testing.T) {
	reg := loadRules(t)
	values := []string{
		"Ångström", "angstrom", "Ärlig", "az", "Zoo", "zoo",
		"Strauß", "Strauss", "côte", "coté", "cote",
		"第2局", "第10局", "Chico", "chico", "cz", "llama",
		"やま", "ヤマ", "山田", "川田",
	}
	for _, name := range reg.Names() {
		r, _ := reg.Get(name)
		for _, numeric := range []bool{false, true} {
			c := collate.New(r, numeric)
			for i := 0; i < len(values); i++ {
				for j := i + 1; j < len(values); j++ {
					cmp := c.Compare(values[i], values[j])
					ki, kj := c.SortKey(values[i]), c.SortKey(values[j])
					keyCmp := compareBytes(ki, kj)
					if cmp != keyCmp {
						t.Errorf("规则 %s numeric=%v: Compare(%q,%q)=%d 但键比较=%d",
							name, numeric, values[i], values[j], cmp, keyCmp)
					}
				}
			}
		}
	}
}

func compareBytes(a, b []byte) int {
	n := len(a)
	if len(b) < n {
		n = len(b)
	}
	for i := 0; i < n; i++ {
		if a[i] != b[i] {
			if a[i] < b[i] {
				return -1
			}
			return 1
		}
	}
	switch {
	case len(a) < len(b):
		return -1
	case len(a) > len(b):
		return 1
	default:
		return 0
	}
}

func TestPrefixConsistency(t *testing.T) {
	reg := loadRules(t)
	c := col(t, reg, "ci")
	data := []string{"Anderson", "ändersson", "ANDERSSON", "Andersen", "Björk", "bjork"}
	prefix := "ander"
	for _, s := range data {
		got := c.StartsWith(s, prefix)
		// 暴力参照：逐字符等价判定。
		want := bruteStartsWith(c, s, prefix)
		if got != want {
			t.Errorf("StartsWith(%q,%q)=%v 暴力=%v", s, prefix, got, want)
		}
	}
	// 键区间必须包含全部命中项。
	lower, upper := c.PrefixKeyRange(prefix)
	for _, s := range data {
		k := c.SortKey(s)
		inRange := compareBytes(k, lower) >= 0 && (upper == nil || compareBytes(k, upper) < 0)
		if c.StartsWith(s, prefix) && !inRange {
			t.Errorf("命中项 %q 落在索引区间之外", s)
		}
	}
}

// bruteStartsWith 用 Compare 构造一个独立于 StartsWith 实现的参照：
// 截等长前缀后要求与 prefix 排序等价。
func bruteStartsWith(c *collate.Collator, s, prefix string) bool {
	sr, pr := []rune(s), []rune(prefix)
	if len(sr) < len(pr) {
		return false
	}
	return c.Equivalent(string(sr[:len(pr)]), prefix)
}
