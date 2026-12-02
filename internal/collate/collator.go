package collate

import (
	"unicode"
)

// tokKind 是排序元素（collation element）的种类。
type tokKind int

const (
	tokRune     tokKind = iota // 普通字符（含收缩得到的独立字母）
	tokMark                    // 组合附加符号，只有二级权重
	tokVariable                // 标点空格
	tokNumeric                 // 一段连续数字
)

type token struct {
	kind    tokKind
	weight  *RuneWeight // tokRune
	markSec int         // tokMark
	rn      rune        // tokVariable / 兜底
	numeric []rune      // tokNumeric
}

// Collator 绑定一条已解析规则与列级开关（数值排序），提供比较、排序键与模式匹配。
type Collator struct {
	rule      *ResolvedRule
	numeric   bool
	truncated int // 0 表示不截断；>0 时只比较该级别及以下
}

// New 基于规则构建 Collator；numeric 为列级“数字按数值大小排”开关，
// 传 false 时退回规则文件自身的 numeric 设置。
func New(rule *ResolvedRule, numeric bool) *Collator {
	return &Collator{rule: rule, numeric: numeric || rule.Numeric}
}

// WithMaxLevel 返回只比较 maxLevel 及以下级别的视图，共享同一条规则与分词逻辑。
// 用于“按比较级别验证”和网页分级展示；原 Collator 不受影响。
func (c *Collator) WithMaxLevel(maxLevel int) *Collator {
	return &Collator{rule: c.rule, numeric: c.numeric, truncated: maxLevel}
}

// Rule 返回底层规则。
func (c *Collator) Rule() *ResolvedRule { return c.rule }

// Numeric 返回数值排序是否开启。
func (c *Collator) Numeric() bool { return c.numeric }

// tokenize 把字符串切成排序元素流。
// 优先级：最长收缩 > 展开 > 标点变量 > 已知字符 > 组合符号 > 数字段 > 兜底。
func (c *Collator) tokenize(s string) []token {
	runes := []rune(s)
	var toks []token
	i := 0
	for i < len(runes) {
		rn := runes[i]

		// 1. 最长匹配的收缩（两个字母合起来当一个字母）。
		if n := c.matchContraction(runes, i); n > 0 {
			text := string(runes[i : i+n])
			con := c.rule.Contractions[text]
			if con == nil {
				con = c.rule.Contractions[lowerString(text)]
			}
			toks = append(toks, token{
				kind:   tokRune,
				weight: &RuneWeight{Primary: con.primary, Sec: 1, Ter: c.caseOf(runes, i, n)},
			})
			i += n
			continue
		}

		// 2. 展开（一个字母当两个字母排，如 ß -> ss、æ -> ae）。
		if exp, ok := c.rule.Expansions[string(rn)]; ok {
			for _, er := range exp {
				w := c.rule.Runes[er]
				toks = append(toks, token{kind: tokRune, weight: w, rn: er})
			}
			i++
			continue
		}

		// 3. 标点/空格变量。
		if c.rule.Variables[rn] {
			toks = append(toks, token{kind: tokVariable, rn: rn})
			i++
			continue
		}

		// 4. 数字段：数值排序开启时先于已知字符识别（数字本身也在权重表里，
		//    但开启 numeric 后必须按整段数值处理）。
		if c.numeric && unicode.IsDigit(rn) {
			j := i
			for j < len(runes) && unicode.IsDigit(runes[j]) {
				j++
			}
			toks = append(toks, token{kind: tokNumeric, numeric: runes[i:j]})
			i = j
			continue
		}

		// 5. 已知字符。
		if w, ok := c.rule.Runes[rn]; ok {
			toks = append(toks, token{kind: tokRune, weight: w})
			i++
			continue
		}

		// 6. 组合附加符号（无间距标记）：挂到前一个普通字符上，独立给二级权重。
		if sec, ok := c.rule.Marks[rn]; ok {
			toks = append(toks, token{kind: tokMark, markSec: sec})
			i++
			continue
		}

		// 7. 数值排序关闭时数字按普通字符逐字走（表里有数字权重；
		//    表外数字兜底成数字段再逐字展开）。
		if unicode.IsDigit(rn) {
			j := i
			for j < len(runes) && unicode.IsDigit(runes[j]) {
				j++
			}
			toks = append(toks, token{kind: tokNumeric, numeric: runes[i:j]})
			i = j
			continue
		}

		// 8. 表外字符：确定性兜底，按码点排在已知字符之后。
		toks = append(toks, token{kind: tokRune, weight: unknownWeight(rn), rn: rn})
		i++
	}
	return toks
}

func (c *Collator) matchContraction(runes []rune, start int) int {
	best := 0
	for text := range c.rule.Contractions {
		cr := []rune(text)
		if start+len(cr) > len(runes) || len(cr) <= best {
			continue
		}
		match := true
		for k, r := range cr {
			got := runes[start+k]
			if got != r && got != unicode.ToUpper(r) && unicode.ToLower(got) != r {
				match = false
				break
			}
		}
		if match {
			best = len(cr)
		}
	}
	return best
}

func (c *Collator) caseOf(runes []rune, start, n int) int {
	for k := start; k < start+n; k++ {
		if unicode.IsUpper(runes[k]) {
			return terUpper
		}
	}
	return terLower
}

func lowerString(s string) string {
	out := make([]rune, 0, len(s))
	for _, r := range s {
		out = append(out, unicode.ToLower(r))
	}
	return string(out)
}

// row 是扁平化后的某一级权重行。Level 取 1..4；Variable 仅 L4 使用。
type row struct {
	level    int
	value    int
	variable bool
	rn       rune
}

// flatten 把排序元素流展开成按级别标注的权重行（保持字符串顺序）。
func (c *Collator) flatten(toks []token) []row {
	var rows []row
	prevNumeric := false
	for _, t := range toks {
		switch t.kind {
		case tokRune:
			rows = append(rows,
				row{level: Level1, value: t.weight.Primary},
				row{level: Level2, value: t.weight.Sec},
				row{level: Level3, value: t.weight.Ter},
			)
			prevNumeric = false
		case tokMark:
			rows = append(rows, row{level: Level2, value: t.markSec})
		case tokVariable:
			if c.rule.VariableMode == VarNonIgnrable {
				rows = append(rows,
					row{level: Level1, value: unknownBase + int(t.rn), variable: true, rn: t.rn},
					row{level: Level2, value: 1, variable: true, rn: t.rn},
					row{level: Level3, value: terLower, variable: true, rn: t.rn},
				)
			} else {
				// 可忽略模式：前三级缺席，只在第四级出现。
				rows = append(rows, row{level: Level4, value: int(t.rn), variable: true, rn: t.rn})
			}
			prevNumeric = false
		case tokNumeric:
			if c.numeric {
				// 相邻两段数字之间插入分隔，防止 2 + 10 与 21 之类串段。
				if prevNumeric {
					rows = append(rows, row{level: Level1, value: numericGap})
				}
				// L1 只放数字段标记：所有数字段一级相同，继续比后续字母。
				rows = append(rows, row{level: Level1, value: numericMarker})
				// L2 先放位数再放数字：位数段实现零填充，使 2(位1,值2) < 10(位2,值10)。
				rows = append(rows, row{level: Level2, value: numericLength + len(t.numeric)})
				for _, d := range t.numeric {
					rows = append(rows, row{level: Level2, value: digitWeightLo + int(d-'0')})
				}
				prevNumeric = true
			} else {
				// 数值排序关闭：数字按普通字符逐字比较。
				for _, d := range t.numeric {
					w := c.rule.Runes[d]
					if w == nil {
						w = unknownWeight(d)
					}
					rows = append(rows,
						row{level: Level1, value: w.Primary},
						row{level: Level2, value: w.Sec},
						row{level: Level3, value: w.Ter},
					)
				}
				prevNumeric = false
			}
		}
	}
	return rows
}

// levelRows 取出某一级真正参与比较的权重行；L2 可按语言规则反向。
func (c *Collator) levelRows(flat []row, level int) []row {
	var out []row
	for _, r := range flat {
		if r.level != level {
			continue
		}
		if level <= Level3 && r.variable {
			continue
		}
		out = append(out, r)
	}
	if c.rule.BackwardLevel == level {
		for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
			out[i], out[j] = out[j], out[i]
		}
	}
	return out
}

// activeLevels 返回规则实际启用的级别序列；截断视图会过滤掉更高的级别。
func (c *Collator) activeLevels() []int {
	levels := []int{Level1}
	for lvl := Level2; lvl <= c.rule.MaxLevel && lvl <= Level3; lvl++ {
		levels = append(levels, lvl)
	}
	// 可忽略标点空格只在其他所有级别相等后才比较，固定挂在最后。
	if c.rule.VariableMode == VarIgnorable {
		levels = append(levels, Level4)
	}
	if c.truncated > 0 {
		var cut []int
		for _, lvl := range levels {
			if lvl <= c.truncated {
				cut = append(cut, lvl)
			}
		}
		return cut
	}
	return levels
}

// ActiveLevels 导出级别序列，供网页与外部工具使用。
func (c *Collator) ActiveLevels() []int { return c.activeLevels() }

// CompareDetail 比较两个字符串，返回 -1/0/1 以及第一个分出大小的级别。
// diffLevel 为 LevelEqual(0) 表示完全相等（含标点级别）。
func (c *Collator) CompareDetail(a, b string) (cmp int, diffLevel int) {
	ta := c.tokenize(a)
	tb := c.tokenize(b)
	fa := c.flatten(ta)
	fb := c.flatten(tb)
	for _, lvl := range c.activeLevels() {
		var ra, rb []row
		if lvl == Level4 {
			ra = c.level4Rows(ta)
			rb = c.level4Rows(tb)
		} else {
			ra = c.levelRows(fa, lvl)
			rb = c.levelRows(fb, lvl)
		}
		n := len(ra)
		if len(rb) < n {
			n = len(rb)
		}
		for i := 0; i < n; i++ {
			if ra[i].value != rb[i].value {
				if ra[i].value < rb[i].value {
					return -1, lvl
				}
				return 1, lvl
			}
		}
		if len(ra) != len(rb) {
			if len(ra) < len(rb) {
				return -1, lvl
			}
			return 1, lvl
		}
	}
	return 0, LevelEqual
}

// level4Rows 按排序元素位置构造 L4 行：非标点为哨兵，标点为码点+基数。
func (c *Collator) level4Rows(toks []token) []row {
	out := make([]row, 0, len(toks))
	for _, t := range toks {
		if t.kind == tokVariable {
			out = append(out, row{level: Level4, value: l4VariableBase + int(t.rn), variable: true, rn: t.rn})
		} else {
			out = append(out, row{level: Level4, value: l4Sentinel})
		}
	}
	return out
}

// Compare 是只返回 -1/0/1 的便捷接口。
func (c *Collator) Compare(a, b string) int {
	cmp, _ := c.CompareDetail(a, b)
	return cmp
}

// CompareTruncated 只比较 maxLevel 及其以下的级别后返回 -1/0/1。
// 例如 maxLevel=1 表示只比第一级（基础字母），大小写与附加符号都不参与。
// 实现上复用 Compare 的全部分词与扁平化逻辑，仅换一张级别表。
func (c *Collator) CompareTruncated(a, b string, maxLevel int) int {
	return c.WithMaxLevel(maxLevel).Compare(a, b)
}

// Equivalent 判断两字符串在规则下是否排序相等（忽略的级别不计）。
func (c *Collator) Equivalent(a, b string) bool {
	return c.Compare(a, b) == 0
}
