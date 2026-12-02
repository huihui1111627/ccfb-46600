package collate

import (
	"fmt"
	"unicode"
)

// RuneWeight 是一个字符（或其大小写形式）的多级权重。
type RuneWeight struct {
	Primary int
	Sec     int // 第二级：附加符号/假名变体
	Ter     int // 第三级：大小写，1=小写，2=大写
}

// Group 是字母表中占一个一级序位的组（一个字母及其全部变体）。
type Group struct {
	Name    string
	Entries []*RuneWeight
	// rune -> 组内条目，构建时填充
	byRune map[rune]*RuneWeight
}

// Contraction 是“多个字母合起来当一个字母排”的收缩规则。
type Contraction struct {
	Text    []rune
	After   *Group
	Upper   string
	primary int
}

// ResolvedRule 是继承链全部展开后的可执行规则。
type ResolvedRule struct {
	Name          string
	Parent        string
	Description   string
	Groups        []*Group
	Runes         map[rune]*RuneWeight
	casePair      map[rune]rune // 小写<->大写伙伴，detach 时成对摘除
	Marks         map[rune]int  // 组合附加符号：只有二级权重
	Variables     map[rune]bool
	Expansions    map[string]string // 一个字母展开成多个字母
	Contractions  map[string]*Contraction
	MaxLevel      int
	BackwardLevel int // 该级别从字符串末尾向前比，0 表示没有
	VariableMode  string
	Numeric       bool
}

// 数值排序保留的权重区间：普通字母一级权重从 PrimaryBase 起步。
const (
	primaryBase = 1000
	primaryStep = 10
	// 数值段保留权重放在独立高值域，避免与普通字符权重混排造成跨串错位。
	numericMarker = 5_000_000 // 数字段起点标记（一级）
	numericGap    = 5_000_001 // 相邻数字段之间的分隔（一级）
	numericLength = 5_000_000 // 数字位数前缀（二级），与数字权重值域分开
	digitWeightLo = 5_000_100
	unknownBase   = 10_000_000 // 配置表外字符的兜底一级权重
	terLower      = 1
	terUpper      = 2
	// L4 标点级别：非标点元素占哨兵位，标点占 码点+基数，保证哨兵 < 任何标点。
	l4Sentinel     = 1
	l4VariableBase = 1_000_000
)

func (r *ResolvedRule) clone() *ResolvedRule {
	cp := &ResolvedRule{
		Name:          r.Name,
		Parent:        r.Parent,
		Description:   r.Description,
		MaxLevel:      r.MaxLevel,
		BackwardLevel: r.BackwardLevel,
		VariableMode:  r.VariableMode,
		Numeric:       r.Numeric,
		Runes:         map[rune]*RuneWeight{},
		casePair:      map[rune]rune{},
		Marks:         map[rune]int{},
		Variables:     map[rune]bool{},
		Expansions:    map[string]string{},
		Contractions:  map[string]*Contraction{},
	}
	// rune -> 克隆出的新权重，组条目按父组顺序重建。
	weightMap := map[*RuneWeight]*RuneWeight{}
	for _, g := range r.Groups {
		ng := &Group{Name: g.Name, byRune: map[rune]*RuneWeight{}}
		for rn, w := range g.byRune {
			if _, ok := weightMap[w]; !ok {
				weightMap[w] = &RuneWeight{Primary: w.Primary, Sec: w.Sec, Ter: w.Ter}
			}
			nw := weightMap[w]
			ng.byRune[rn] = nw
			cp.Runes[rn] = nw
		}
		seen := map[*RuneWeight]bool{}
		for _, w := range g.Entries {
			nw := weightMap[w]
			if seen[nw] {
				continue
			}
			seen[nw] = true
			ng.Entries = append(ng.Entries, nw)
		}
		cp.Groups = append(cp.Groups, ng)
	}
	for rn, sec := range r.Marks {
		cp.Marks[rn] = sec
	}
	for a, b := range r.casePair {
		cp.casePair[a] = b
	}
	for rn := range r.Variables {
		cp.Variables[rn] = true
	}
	for k, v := range r.Expansions {
		cp.Expansions[k] = v
	}
	for k, c := range r.Contractions {
		text := append([]rune(nil), c.Text...)
		cp.Contractions[k] = &Contraction{Text: text, Upper: c.Upper}
	}
	return cp
}

func (r *ResolvedRule) appendGroups(js []jsonGroup, sink ...*[]*Group) error {
	var target *[]*Group
	if len(sink) > 0 {
		target = sink[0]
	} else {
		target = &r.Groups
	}
	for _, jg := range js {
		g := &Group{Name: jg.Name, byRune: map[rune]*RuneWeight{}}
		for _, je := range jg.Entries {
			rn, err := singleRune(je.Rune)
			if err != nil {
				return fmt.Errorf("组 %s 的条目非法: %w", jg.Name, err)
			}
			if _, exists := r.Runes[rn]; exists {
				return fmt.Errorf("字符 %q 在规则 %s 中重复定义", je.Rune, r.Name)
			}
			w := &RuneWeight{Sec: je.Sec, Ter: terLower}
			g.Entries = append(g.Entries, w)
			g.byRune[rn] = w
			r.Runes[rn] = w
			if je.Upper != "" {
				up, err := singleRune(je.Upper)
				if err != nil {
					return fmt.Errorf("组 %s 的 upper 非法: %w", jg.Name, err)
				}
				if _, exists := r.Runes[up]; exists {
					return fmt.Errorf("字符 %q 在规则 %s 中重复定义", je.Upper, r.Name)
				}
				uw := &RuneWeight{Sec: je.Sec, Ter: terUpper}
				g.Entries = append(g.Entries, uw)
				g.byRune[up] = uw
				r.Runes[up] = uw
				r.casePair[rn] = up
				r.casePair[up] = rn
			}
		}
		*target = append(*target, g)
	}
	return nil
}

func (r *ResolvedRule) addEntries(g *Group, entries []jsonEntry) error {
	for _, je := range entries {
		rn, err := singleRune(je.Rune)
		if err != nil {
			return err
		}
		if _, exists := r.Runes[rn]; exists {
			return fmt.Errorf("字符 %q 在规则 %s 中重复定义", je.Rune, r.Name)
		}
		w := &RuneWeight{Sec: je.Sec, Ter: terLower}
		g.Entries = append(g.Entries, w)
		g.byRune[rn] = w
		r.Runes[rn] = w
		if je.Upper != "" {
			up, err := singleRune(je.Upper)
			if err != nil {
				return err
			}
			if _, exists := r.Runes[up]; exists {
				return fmt.Errorf("字符 %q 在规则 %s 中重复定义", je.Upper, r.Name)
			}
			uw := &RuneWeight{Sec: je.Sec, Ter: terUpper}
			g.Entries = append(g.Entries, uw)
			g.byRune[up] = uw
			r.Runes[up] = uw
			r.casePair[rn] = up
			r.casePair[up] = rn
		}
	}
	return nil
}

func (r *ResolvedRule) findGroup(name string) *Group {
	for _, g := range r.Groups {
		if g.Name == name {
			return g
		}
	}
	return nil
}

func (r *ResolvedRule) groupIndex(target *Group) int {
	for i, g := range r.Groups {
		if g == target {
			return i
		}
	}
	return -1
}

// groupOfRune 反查字符当前所在组。
func (r *ResolvedRule) groupOfRune(rn rune) *Group {
	for _, g := range r.Groups {
		if _, ok := g.byRune[rn]; ok {
			return g
		}
	}
	return nil
}

// detach 把字符（连同其大小写伙伴）从所在组摘除，空组删除。
func (r *ResolvedRule) detach(rnStr string) error {
	rn, err := singleRune(rnStr)
	if err != nil {
		return err
	}
	if _, ok := r.Runes[rn]; !ok {
		return fmt.Errorf("字符 %q 未在规则中定义，无法 detach", rnStr)
	}
	g := r.groupOfRune(rn)
	if g == nil {
		return fmt.Errorf("字符 %q 找不到所属组", rnStr)
	}
	// 收集大小写伙伴链。
	gone := map[rune]bool{rn: true}
	if partner, ok := r.casePair[rn]; ok {
		gone[partner] = true
	}
	removedWeights := map[*RuneWeight]bool{}
	for gr := range gone {
		if w, ok := r.Runes[gr]; ok {
			removedWeights[w] = true
		}
	}
	kept := make([]*RuneWeight, 0, len(g.Entries))
	for _, ew := range g.Entries {
		if !removedWeights[ew] {
			kept = append(kept, ew)
		}
	}
	g.Entries = kept
	for gr := range gone {
		delete(g.byRune, gr)
		delete(r.Runes, gr)
		delete(r.casePair, gr)
	}
	if len(g.Entries) == 0 {
		idx := r.groupIndex(g)
		r.Groups = append(r.Groups[:idx], r.Groups[idx+1:]...)
	}
	return nil
}

// rebuildPrimary 按组顺序重新分配一级权重，并把收缩规则插到锚点组之后。
func (r *ResolvedRule) rebuildPrimary() error {
	// 先给普通组编号。
	groupPrimary := map[*Group]int{}
	next := primaryBase
	for _, g := range r.Groups {
		groupPrimary[g] = next
		next += primaryStep
	}
	// 收缩规则：锚点组之后、下一个组之前，按名字稳定排列。
	contracts := make([]*Contraction, 0, len(r.Contractions))
	for _, c := range r.Contractions {
		anchor := r.findGroup(anchorNameOf(r, c))
		if anchor == nil {
			return fmt.Errorf("收缩 %s 的锚点组已不存在", string(c.Text))
		}
		c.After = anchor
		contracts = append(contracts, c)
	}
	// 锚点相同的收缩按文本排序，保证确定性。
	sortContracts(contracts)
	contractAfterAnchor := map[*Group][]*Contraction{}
	for _, c := range contracts {
		contractAfterAnchor[c.After] = append(contractAfterAnchor[c.After], c)
	}
	// 重新计算一级权重：组与收缩共用一条递增序列。
	next = primaryBase
	for _, g := range r.Groups {
		p := next
		next += primaryStep
		groupPrimary[g] = p
		for _, w := range g.Entries {
			w.Primary = p
		}
		for _, c := range contractAfterAnchor[g] {
			c.primary = next
			next += primaryStep
		}
	}
	// 展开规则的目标字符必须存在于权重表。
	for src, expands := range r.Expansions {
		for _, rn := range expands {
			if _, ok := r.Runes[rn]; !ok {
				return fmt.Errorf("规则 %s 的展开 %q->%q 中字符 %q 未定义", r.Name, src, expands, string(rn))
			}
		}
	}
	return nil
}

func anchorNameOf(r *ResolvedRule, c *Contraction) string {
	for _, g := range r.Groups {
		if g == c.After {
			return g.Name
		}
	}
	if c.After != nil {
		return c.After.Name
	}
	return ""
}

func sortContracts(cs []*Contraction) {
	for i := 1; i < len(cs); i++ {
		for j := i; j > 0 && string(cs[j-1].Text) > string(cs[j].Text); j-- {
			cs[j-1], cs[j] = cs[j], cs[j-1]
		}
	}
}

// unknownWeight 为配置表外的字符生成确定性兜底权重（排在已知字符之后，按码点排序）。
func unknownWeight(rn rune) *RuneWeight {
	return &RuneWeight{Primary: unknownBase + int(rn), Sec: 1, Ter: terLower}
}

func isUpperRune(rn rune) bool {
	return unicode.IsUpper(rn)
}
