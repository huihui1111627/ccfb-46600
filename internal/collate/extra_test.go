package collate_test

import (
	"path/filepath"
	"testing"

	"curlingdb/internal/collate"
)

// TestPunctuationLevel4 验证可忽略标点/空格：
// 前三级完全相等时才在第四级参与比较，且排序键与 Compare 方向一致。
func TestPunctuationLevel4(t *testing.T) {
	c := col(t, loadRules(t), "base")
	cases := []struct {
		a, b string
		want int
		lvl  int
	}{
		{"abc", "abc", 0, collate.LevelEqual}, // 完全相等
		{"abc", "a bc", -1, collate.Level4},   // 仅空格位置差异
		{"ab c", "abc", 1, collate.Level4},    // 同上反向
		// 连字符 U+002D 大于空格 U+0020，第四级按码点分出。
		{"a-b", "a b", 1, collate.Level4},
	}
	for _, tc := range cases {
		got, lvl := c.CompareDetail(tc.a, tc.b)
		if got != tc.want || lvl != tc.lvl {
			t.Errorf("CompareDetail(%q,%q)=(%d,%d) 期望 (%d,%d)", tc.a, tc.b, got, lvl, tc.want, tc.lvl)
		}
		// 前三级截断比较必须相等。
		if c.CompareTruncated(tc.a, tc.b, collate.Level3) != 0 {
			t.Errorf("%q 与 %q 在前三级应相等（标点可忽略）", tc.a, tc.b)
		}
		// 排序键方向一致。
		if kc := compareBytes(c.SortKey(tc.a), c.SortKey(tc.b)); kc != got {
			t.Errorf("SortKey 方向 %d 与 Compare %d 不一致 (%q,%q)", kc, got, tc.a, tc.b)
		}
	}
}

// TestBackwardLevelTruncation 验证反向二级规则在截断视图下行为正确：
// 截断到一级时附加符号完全不参与，截断到二级时按从后往前比较。
func TestBackwardLevelTruncation(t *testing.T) {
	c := col(t, loadRules(t), "fr")
	// 一级相同：côte 与 cote 截断到 L1 必须相等。
	if c.CompareTruncated("côte", "cote", collate.Level1) != 0 {
		t.Errorf("fr L1 截断：côte 与 cote 应相等")
	}
	// 二级反向：最后一个差异决定次序。
	if c.CompareTruncated("côte", "coté", collate.Level2) >= 0 {
		t.Errorf("fr L2 截断（反向）：côte 应在 coté 之前")
	}
	// 全级别结果应与截断到 L2 一致（二者三级也相同）。
	if c.Compare("côte", "coté") != c.CompareTruncated("côte", "coté", collate.Level2) {
		t.Errorf("fr: 全级别与 L2 截断结果应一致")
	}
}

// TestContractionExpansionExplicit 明确验证“两字母当一个”与“一字母当两个”。
func TestContractionExpansionExplicit(t *testing.T) {
	reg := loadRules(t)
	esOld := col(t, reg, "es_old")
	cs := col(t, reg, "cs")
	dp := col(t, reg, "de_phone")

	// 收缩：es_old 里 ch 是一个字母，排在 c 之后，所以 ch... 整体在 cz... 之后。
	if esOld.Compare("ch", "cz") <= 0 {
		t.Errorf("es_old: 收缩 ch 应排在 cz 之后")
	}
	// cs 里 ch 收缩排在 h 之后。
	if cs.Compare("hz", "ch") >= 0 {
		t.Errorf("cs: 收缩 ch 应在 hz 之后")
	}
	// 展开：de_phone 里 ß 当两个字母 ss。
	if dp.Compare("Strauß", "Strauss") != 0 {
		t.Errorf("de_phone: ß 展开为 ss 后应与 Strauss 相等")
	}
	if dp.Compare("große", "grosse") != 0 {
		t.Errorf("de_phone: Größe/große 的 ß 应展开为 ss")
	}
}

// TestRegistryFromCustomDir 验证规则只来自本地目录，不触碰系统 locale。
func TestRegistryFromCustomDir(t *testing.T) {
	dir := filepath.Join("..", "..", "config", "rules")
	reg, err := collate.LoadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(reg.Names()) != 12 {
		t.Fatalf("规则数 = %d，期望 12", len(reg.Names()))
	}
	if _, err := reg.Get("not-exist"); err == nil {
		t.Errorf("未知规则应报错")
	}
}

// TestNumericPrefixMatching 验证数值排序下数字段按前导数字做前缀匹配：
// '第1%' 必须同时命中第1局与第10/11/12局，且与索引区间不冲突。
func TestNumericPrefixMatching(t *testing.T) {
	reg := loadRules(t)
	r, _ := reg.Get("base")
	num := collate.New(r, true)
	data := []string{"第1局", "第10局", "第11局", "第2局", "第20局", "第3局"}
	hit := func(prefix string) []string {
		var out []string
		for _, s := range data {
			if num.StartsWith(s, prefix) {
				out = append(out, s)
			}
		}
		return out
	}
	got1 := hit("第1")
	want1 := []string{"第1局", "第10局", "第11局"}
	if !sameStrings(got1, want1) {
		t.Errorf("前缀 第1 命中 %v，期望 %v", got1, want1)
	}
	got2 := hit("第2")
	want2 := []string{"第2局", "第20局"}
	if !sameStrings(got2, want2) {
		t.Errorf("前缀 第2 命中 %v，期望 %v", got2, want2)
	}
	// 每个命中项都必须落在索引键区间内。
	lo, up := num.PrefixKeyRange("第1")
	for _, s := range want1 {
		k := num.SortKey(s)
		if compareBytes(k, lo) < 0 || (up != nil && compareBytes(k, up) >= 0) {
			t.Errorf("命中项 %q 不在索引键区间内", s)
		}
	}
	// 非数值排序时数字按普通字符逐字比较，前缀语义同样按前导元素判定。
	plain := collate.New(r, false)
	if plain.StartsWith("第2局", "第1") {
		t.Errorf("普通模式：第2局 不应以前缀 第1 开头")
	}
	if !plain.StartsWith("第10局", "第1") {
		t.Errorf("普通模式：第10局 应以前缀 第1 开头（前导字符 第、1 相同）")
	}
}

func sameStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	seen := map[string]int{}
	for _, s := range a {
		seen[s]++
	}
	for _, s := range b {
		if seen[s] == 0 {
			return false
		}
		seen[s]--
	}
	return true
}
