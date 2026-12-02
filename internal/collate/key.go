package collate

// encodeUint 把非负整数按 6 位一组编码为保留字典序的字节序列，最小字节为 1。
// 例如 1 -> 01，64 -> 02 01，天然保持数值大小顺序。
func encodeUint(v int) []byte {
	if v <= 0 {
		return []byte{1}
	}
	var rev []byte
	for v > 0 {
		rev = append(rev, byte(1+(v&0x3f)))
		v >>= 6
	}
	out := make([]byte, len(rev))
	for i, b := range rev {
		out[len(rev)-1-i] = b
	}
	return out
}

// SortKey 生成可直接按字节字典序比较的排序键。
// 结构：各级别一段（段内 6 位编码权重，段尾 0 分隔），级别顺序与 Compare 完全一致，
// 因此 keyA < keyB 当且仅当 Compare(a,b) < 0。
// L4 段按排序元素的原始位置对齐：非标点元素占固定哨兵位，标点元素占其码点位，
// 这样“标点只在其他级别全相等后按位置参与比较”与 Compare 的逐元素比较同构。
func (c *Collator) SortKey(s string) []byte {
	toks := c.tokenize(s)
	flat := c.flatten(toks)
	var key []byte
	for _, lvl := range c.activeLevels() {
		if lvl == Level4 {
			key = append(key, c.level4Segment(toks)...)
		} else {
			rows := c.levelRows(flat, lvl)
			for _, r := range rows {
				key = append(key, encodeUint(r.value)...)
			}
		}
		key = append(key, 0) // 级别分隔符
	}
	return key
}

// level4Segment 构造与排序元素位置对齐的标点级别段。
func (c *Collator) level4Segment(toks []token) []byte {
	var seg []byte
	for _, t := range toks {
		if t.kind == tokVariable {
			seg = append(seg, encodeUint(l4VariableBase+int(t.rn))...)
		} else {
			seg = append(seg, encodeUint(l4Sentinel)...)
		}
	}
	return seg
}

// PrefixKeyRange 返回前缀 p 在第一级排序键空间里的下界与开区间上界。
// 索引扫描 [lower, upper) 得到候选集，再用 StartsWith 按同一套规则过滤，
// 保证与逐行暴力比较的结果完全一致（索引只负责加速，不负责最终判定）。
//
// 区间完全定义在 L1 段上：候选串的 L1 权重序列必须以 p 的 L1 序列为前缀，
// 二级/三级差异（大小写、附加符号）不影响是否进候选，交给 StartsWith 终判。
// lower = p 的 L1 编码后接段分隔符 0；upper = 同序列后接满值哨兵，
// 因此恰好等于前缀序列（串更短）和继续延伸（串更长）的键都落在区间内。
func (c *Collator) PrefixKeyRange(p string) (lower, upper []byte) {
	flat := c.flatten(c.tokenize(p))
	rows := c.levelRows(flat, Level1)
	if len(rows) == 0 {
		// 前缀只含可忽略字符：无法收窄范围，全表扫描。
		return nil, nil
	}
	var l1 []byte
	for _, r := range rows {
		l1 = append(l1, encodeUint(r.value)...)
	}
	lower = append(append([]byte{}, l1...), 0)
	upper = append(append([]byte{}, l1...), prefixSentinel...)
	return lower, upper
}

// prefixSentinel 是一个两字节的满值序列，大于任意单权重编码，
// 也大于段分隔符 0，构成排他上界。
var prefixSentinel = []byte{0x7f, 0x7f}

// StartsWith 按当前规则判断 s 是否以前缀 p 开头（忽略大小写/附加符号/标点按规则生效）。
// 判定与 Compare 共用同一份分词与权重逻辑，保证语义一致。
// 数字段按 SQL 前缀语义处理：前缀的数字是串中数字段的前导数字即命中（'1' 命中 '10'），
// 这样第1局、第10局、第11局都能被 '第1%' 找到。
func (c *Collator) StartsWith(s, prefix string) bool {
	st := c.tokenize(s)
	pt := c.tokenize(prefix)
	si, pi := 0, 0
	// 跳过可忽略变量后，按有效排序元素对齐比较。
	for pi < len(pt) {
		se, ok1 := nextEffective(st, si)
		pe, ok2 := nextEffective(pt, pi)
		if !ok1 || !ok2 {
			return false
		}
		// 数字段：前缀数字必须是串数字段的前导序列（逐位等价）。
		if se.tok.kind == tokNumeric && pe.tok.kind == tokNumeric {
			if !digitsArePrefix(se.tok.numeric, pe.tok.numeric) {
				return false
			}
		} else if !c.tokensEquivalent(se, pe) {
			return false
		}
		si = se.idx + 1
		pi = pe.idx + 1
	}
	return true
}

// digitsArePrefix 判断 prefix 数字是否为 s 数字的前导序列。
func digitsArePrefix(sDigits, prefixDigits []rune) bool {
	if len(prefixDigits) > len(sDigits) {
		return false
	}
	for i, d := range prefixDigits {
		if sDigits[i] != d {
			return false
		}
	}
	return true
}

type indexedToken struct {
	idx int
	tok token
}

// nextEffective 返回从 from 起第一个不是“可忽略标点”的元素。
func nextEffective(toks []token, from int) (indexedToken, bool) {
	for i := from; i < len(toks); i++ {
		if toks[i].kind == tokVariable {
			continue
		}
		return indexedToken{idx: i, tok: toks[i]}, true
	}
	return indexedToken{}, false
}

// tokensEquivalent 在规则启用的级别内判断两个排序元素是否等价。
func (c *Collator) tokensEquivalent(a, b indexedToken) bool {
	ra := c.flatten([]token{a.tok})
	rb := c.flatten([]token{b.tok})
	for _, lvl := range c.activeLevels() {
		if lvl == Level4 {
			continue // 标点级别不参与前缀命中
		}
		xa := c.levelRows(ra, lvl)
		xb := c.levelRows(rb, lvl)
		if len(xa) != len(xb) {
			return false
		}
		for i := range xa {
			if xa[i].value != xb[i].value {
				return false
			}
		}
	}
	return true
}

// Like 支持 SQL 风格模式：% 任意序列，_ 任意单个有效元素，其余按规则前缀式匹配。
// 无通配符时退化为全等比较（走 Equivalent），% 结尾时走 StartsWith。
func (c *Collator) Like(s, pattern string) bool {
	runes := []rune(pattern)
	hasWildcard := false
	for _, r := range runes {
		if r == '%' || r == '_' {
			hasWildcard = true
			break
		}
	}
	if !hasWildcard {
		return c.Equivalent(s, pattern)
	}
	// 常见形态 prefix%：直接走前缀逻辑并命中索引。
	if n := len(runes); n > 0 && runes[n-1] == '%' && !containsRune(runes[:n-1], '%') && !containsRune(runes[:n-1], '_') {
		return c.StartsWith(s, string(runes[:n-1]))
	}
	return c.likeBacktrack(s, runes)
}

func containsRune(rs []rune, target rune) bool {
	for _, r := range rs {
		if r == target {
			return true
		}
	}
	return false
}

// likeBacktrack 处理任意位置的 % 与 _；在有效排序元素序列上做回溯匹配。
func (c *Collator) likeBacktrack(s string, pattern []rune) bool {
	var st []token
	for _, t := range c.tokenize(s) {
		if t.kind == tokVariable {
			continue
		}
		st = append(st, t)
	}
	// 模式也按规则分词，通配符单独保留。
	type pe struct {
		wild bool
		one  bool
		tok  token
	}
	var pes []pe
	i := 0
	runes := pattern
	for i < len(runes) {
		switch runes[i] {
		case '%':
			pes = append(pes, pe{wild: true})
			i++
		case '_':
			pes = append(pes, pe{wild: true, one: true})
			i++
		default:
			j := i
			for j < len(runes) && runes[j] != '%' && runes[j] != '_' {
				j++
			}

			for _, t := range c.tokenize(string(runes[i:j])) {
				if t.kind == tokVariable {
					continue
				}
				pes = append(pes, pe{tok: t})
			}
			i = j
		}
	}

	// 回溯：si 为有效元素下标，pi 为模式下标。
	var rec func(si, pi int) bool
	rec = func(si, pi int) bool {
		for pi < len(pes) {
			p := pes[pi]
			switch {
			case p.wild && p.one:
				if si >= len(st) {
					return false
				}
				si++
				pi++
			case p.wild:
				if pi == len(pes)-1 {
					return true // 结尾 % 吃掉剩余全部
				}
				for k := si; k <= len(st); k++ {
					if rec(k, pi+1) {
						return true
					}
				}
				return false
			default:
				if si >= len(st) {
					return false
				}
				if !c.tokensEquivalent(indexedToken{idx: 0, tok: st[si]}, indexedToken{idx: 0, tok: p.tok}) {
					return false
				}
				si++
				pi++
			}
		}
		return si == len(st)
	}
	return rec(0, 0)
}
