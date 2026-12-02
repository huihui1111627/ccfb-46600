// Package gentest 用固定种子生成多语言姓名与混合字符串数据，
// 不依赖随机源之外的任何外部状态，保证测试可复现。
package gentest

import (
	"fmt"
	"math/rand"
)

// NamePool 按语言/地区分组的运动员姓名素材（含带符号字母、假名、汉字、收缩与展开字符）。
var NamePool = map[string][]string{
	"se": {
		"Andersson", "Ängström", "Åkesson", "Öberg", "Lindqvist",
		"Svensson", "Björk", "Wallenberg", "Viklund", "Strömberg",
		"Norrgården", "Malmö", "Göteborg", "Åhlen", "Älvdalen",
	},
	"no": {
		"Hansen", "Bjørnstad", "Ålesund", "Ægirsson", "Sørensen",
		"Østby", "Vågø", "Nygård", "Bø", "Åsheim",
	},
	"de": {
		"Müller", "Schmidt", "Strauß", "Größe", "Schröder",
		"Bäcker", "Köhler", "Jäger", "Füße", "Öztürk",
		"Weiß", "Böhme", "Dürer", "Möbius", "Nüsslein",
	},
	"fr": {
		"Martin", "Côté", "Résumé", "Lefèvre", "Chloé",
		"Élodie", "Gaëlle", "Hélène", "Jérôme", "Noël",
		"Pépin", "Renée", "Sébastien", "Thérèse", "Vëronique",
	},
	"es": {
		"Chico", "Chávez", "Llamas", "Llobet", "Muñoz",
		"Churruca", "Castillo", "Llorente", "Ñandú", "Chile",
		"Corazón", "Chimichanga", "Lluvia", "Chacón", "Macías",
	},
	"cs": {
		"Čech", "Chalupa", "Šimek", "Žižka", "Řehák",
		"Dvořák", "Beneš", "Chlum", "Štěpán", "Čáslavka",
	},
	"ja": {
		"やまだ", "タナカ", "さとう", "サトウ", "すずき",
		"カワムラ", "たなか", "ヤマダ", "わたなべ", "イトウ",
		"こばやし", "ホンダ", "あおき", "キムラ", "まつもと",
	},
	"zh": {
		"王楠", "李娜", "张伟", "刘洋", "陈晨",
		"高山", "林川", "山田", "小川", "田中",
		"南方", "日本", "周日", "高林", "南川",
	},
}

// Punctuation 用于制造可忽略变量差异。
var Punctuation = []string{" ", "-", ".", ",", "'", "、", "。"}

// Digits 用于数值排序验证。
var Digits = []string{"0", "1", "2", "3", "9", "10", "21", "100", "200", "02", "007"}

// Corpus 是生成出的字符串语料。
type Corpus struct {
	Strings []string
	// Prefixes 是从语料中抽取的前缀，用于前缀查询验证。
	Prefixes []string
}

// Generate 用固定种子构造语料：基础姓名 + 随机大小写/附加符号/标点变体 + 数字串。
// seed 固定即输出固定，与机器区域设置无关。
func Generate(seed int64, perName int) Corpus {
	rng := rand.New(rand.NewSource(seed))
	var base []string
	for _, region := range []string{"se", "no", "de", "fr", "es", "cs", "ja", "zh"} {
		base = append(base, NamePool[region]...)
	}
	seen := map[string]bool{}
	add := func(s string) {
		if !seen[s] {
			seen[s] = true
		}
	}
	for _, name := range base {
		add(name)
	}
	var out []string
	flush := func(s string) {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	for _, name := range base {
		for k := 0; k < perName; k++ {
			s := name
			r := rng.Intn(6)
			switch r {
			case 0:
				s = upperFirst(s)
			case 1:
				s = lowerAll(s)
			case 2:
				s = insertPunct(s, rng)
			case 3:
				s = upperFirst(s)
				s = insertPunct(s, rng)
			case 4:
				s = accentFlip(s, rng)
			case 5:
				s = lowerAll(s)
				s = accentFlip(s, rng)
			}
			flush(s)
		}
	}
	// 数字混合串：第N局 / Game N / Round-N。
	for _, d := range Digits {
		flush("第" + d + "局")
		flush("Game " + d)
		flush("Round-" + d)
	}
	all := append([]string{}, base...)
	all = append(all, out...)

	// 前缀：每个字符串取 1~3 个 rune 的前缀，附带一个全小写副本。
	var prefixes []string
	prefSeen := map[string]bool{}
	for _, s := range all {
		runes := []rune(s)
		for n := 1; n <= 3 && n < len(runes); n++ {
			p := string(runes[:n])
			if !prefSeen[p] {
				prefSeen[p] = true
				prefixes = append(prefixes, p)
			}
			low := lowerAll(p)
			if !prefSeen[low] {
				prefSeen[low] = true
				prefixes = append(prefixes, low)
			}
		}
	}
	return Corpus{Strings: all, Prefixes: prefixes}
}

func upperFirst(s string) string {
	runes := []rune(s)
	if len(runes) == 0 {
		return s
	}
	// 只处理拉丁字母，假名/汉字没有大小写。
	for i, r := range runes {
		if isLatin(r) {
			runes[i] = toUpperRune(r)
			break
		}
	}
	return string(runes)
}

func lowerAll(s string) string {
	runes := []rune(s)
	for i, r := range runes {
		if isLatin(r) {
			runes[i] = toLowerRune(r)
		}
	}
	return string(runes)
}

func insertPunct(s string, rng *rand.Rand) string {
	runes := []rune(s)
	if len(runes) < 3 {
		return s
	}
	pos := 1 + rng.Intn(len(runes)-2)
	mark := Punctuation[rng.Intn(len(Punctuation))]
	out := make([]rune, 0, len(runes)+1)
	out = append(out, runes[:pos]...)
	out = append(out, []rune(mark)...)
	out = append(out, runes[pos:]...)
	return string(out)
}

// accentFlip 对带符号拉丁字母做等价替换：ä↔a、é↔e 之类，
// 用于验证“少输一个带点字母”时在 ci 等规则下仍能命中。
func accentFlip(s string, rng *rand.Rand) string {
	flip := map[rune]rune{
		'ä': 'a', 'ö': 'o', 'ü': 'u', 'å': 'a', 'æ': 'a', 'ø': 'o',
		'é': 'e', 'è': 'e', 'ê': 'e', 'ë': 'e',
		'á': 'a', 'à': 'a', 'â': 'a', 'ã': 'a',
		'ó': 'o', 'ò': 'o', 'ô': 'o', 'õ': 'o',
		'ú': 'u', 'ù': 'u', 'û': 'u',
		'č': 'c', 'š': 's', 'ž': 'z', 'ř': 'r', 'ñ': 'n', 'ç': 'c',
		'Ä': 'A', 'Ö': 'O', 'Ü': 'U', 'Å': 'A',
		'É': 'E', 'È': 'E', 'Ê': 'E',
		'Á': 'A', 'À': 'A', 'Â': 'A',
		'Č': 'C', 'Š': 'S', 'Ž': 'Z', 'Ř': 'R', 'Ñ': 'N', 'Ç': 'C',
	}
	runes := []rune(s)
	var candidates []int
	for i, r := range runes {
		if _, ok := flip[r]; ok {
			candidates = append(candidates, i)
		}
	}
	if len(candidates) == 0 {
		return s
	}
	pos := candidates[rng.Intn(len(candidates))]
	runes[pos] = flip[runes[pos]]
	return string(runes)
}

func isLatin(r rune) bool {
	return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= 0xC0 && r <= 0x024F)
}

// toUpperRune/toLowerRune 只覆盖语料里出现的字符，避免依赖系统 locale。
func toUpperRune(r rune) rune {
	if r >= 'a' && r <= 'z' {
		return r - 32
	}
	if u, ok := upperMap[r]; ok {
		return u
	}
	return r
}

func toLowerRune(r rune) rune {
	if r >= 'A' && r <= 'Z' {
		return r + 32
	}
	if l, ok := lowerMap[r]; ok {
		return l
	}
	return r
}

var upperMap = map[rune]rune{
	'ä': 'Ä', 'ö': 'Ö', 'ü': 'Ü', 'å': 'Å', 'æ': 'Æ', 'ø': 'Ø',
	'é': 'É', 'è': 'È', 'ê': 'Ê', 'ë': 'Ë', 'á': 'Á', 'à': 'À',
	'â': 'Â', 'ã': 'Ã', 'ó': 'Ó', 'ò': 'Ò', 'ô': 'Ô', 'õ': 'Õ',
	'ú': 'Ú', 'ù': 'Ù', 'û': 'Û', 'č': 'Č', 'š': 'Š', 'ž': 'Ž',
	'ř': 'Ř', 'ñ': 'Ñ', 'ç': 'Ç', 'ß': 'ẞ',
}
var lowerMap = reverseMap(upperMap)

func reverseMap(m map[rune]rune) map[rune]rune {
	out := make(map[rune]rune, len(m))
	for k, v := range m {
		out[v] = k
	}
	return out
}

// Describe 输出语料统计，供测试日志使用。
func (c Corpus) Describe() string {
	return fmt.Sprintf("strings=%d prefixes=%d", len(c.Strings), len(c.Prefixes))
}
