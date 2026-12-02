// Package collate 实现不依赖操作系统区域设置的多级权重字符串排序规则子系统。
// 规则数据全部来自本地 JSON 配置文件，语言规则可在基础规则上只写差异部分。
package collate

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
)

// 比较级别。0 表示相等，L1..L4 依次是第一级到第四级（第四级为标点/空格级别）。
const (
	LevelEqual = 0
	Level1     = 1 // 基础字母
	Level2     = 2 // 附加符号
	Level3     = 3 // 大小写
	Level4     = 4 // 标点/空格（其他所有级别相等后才参与）
	MaxLevel   = Level4
)

// 可变字符（标点空格）的处理模式。
const (
	VarIgnorable   = "ignorable"    // 第一级到第三级忽略，只在第四级比较
	VarNonIgnrable = "nonignorable" // 第一级即参与比较（移位）
)

type jsonFile struct {
	Name             string          `json:"name"`
	Inherits         string          `json:"inherits"`
	Description      string          `json:"description"`
	MaxLevel         *int            `json:"maxLevel"`
	BackwardLevel    *int            `json:"backwardLevel"`
	VariableMode     string          `json:"variableMode"`
	Numeric          *bool           `json:"numeric"`
	Groups           []jsonGroup     `json:"groups"`
	Marks            []jsonMark      `json:"marks"`
	Variables        []jsonVariable  `json:"variables"`
	Expansions       []jsonExpansion `json:"expansions"`
	Detach           []string        `json:"detach"`
	AddAfter         *jsonAddAfter   `json:"addAfter"`
	AddEntriesTo     *jsonAddEntries `json:"addEntriesToGroup"`
	Contractions     []jsonContrac   `json:"contractions"`
	RemoveExpansions []string        `json:"removeExpansions"`
}

type jsonGroup struct {
	Name    string      `json:"name"`
	Entries []jsonEntry `json:"entries"`
}

type jsonEntry struct {
	Rune  string `json:"rune"`
	Upper string `json:"upper"`
	Sec   int    `json:"sec"`
}

type jsonMark struct {
	Rune string `json:"rune"`
	Sec  int    `json:"sec"`
}

type jsonVariable struct {
	Rune string `json:"rune"`
}

type jsonExpansion struct {
	Rune    string `json:"rune"`
	Expands string `json:"expands"`
}

type jsonAddAfter struct {
	Anchor string      `json:"anchor"`
	Groups []jsonGroup `json:"groups"`
}

type jsonAddEntries struct {
	Group   string      `json:"group"`
	Entries []jsonEntry `json:"entries"`
}

type jsonContrac struct {
	Name  string `json:"name"`
	Text  string `json:"text"`
	After string `json:"after"`
	Upper string `json:"upper"`
}

// Registry 是从本地目录加载的全部规则的集合。
type Registry struct {
	dir   string
	raw   map[string]*jsonFile
	rules map[string]*ResolvedRule
}

// LoadDir 从目录读取全部 *.json 规则文件并解析继承链。
func LoadDir(dir string) (*Registry, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("读取规则目录失败: %w", err)
	}
	reg := &Registry{dir: dir, raw: map[string]*jsonFile{}, rules: map[string]*ResolvedRule{}}
	for _, e := range entries {
		if e.IsDir() || filepath.Ext(e.Name()) != ".json" {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			return nil, err
		}
		var jf jsonFile
		if err := json.Unmarshal(data, &jf); err != nil {
			return nil, fmt.Errorf("解析规则文件 %s 失败: %w", e.Name(), err)
		}
		if jf.Name == "" {
			return nil, fmt.Errorf("规则文件 %s 缺少 name", e.Name())
		}
		if _, dup := reg.raw[jf.Name]; dup {
			return nil, fmt.Errorf("规则名重复: %s", jf.Name)
		}
		reg.raw[jf.Name] = &jf
	}
	// 解析全部规则；Get 内部带缓存与环检测。
	names := make([]string, 0, len(reg.raw))
	for name := range reg.raw {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if _, err := reg.Get(name); err != nil {
			return nil, err
		}
	}
	return reg, nil
}

// Names 返回按字母序排列的全部规则名。
func (r *Registry) Names() []string {
	names := make([]string, 0, len(r.rules))
	for name := range r.rules {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// Dir 返回规则目录路径。
func (r *Registry) Dir() string { return r.dir }

// Get 按名取已解析规则，支持继承链，带环检测。
func (r *Registry) Get(name string) (*ResolvedRule, error) {
	if rule, ok := r.rules[name]; ok {
		return rule, nil
	}
	jf, ok := r.raw[name]
	if !ok {
		return nil, fmt.Errorf("未知排序规则: %s", name)
	}
	return r.resolve(jf, map[string]bool{})
}

func (r *Registry) resolve(jf *jsonFile, stack map[string]bool) (*ResolvedRule, error) {
	if rule, ok := r.rules[jf.Name]; ok {
		return rule, nil
	}
	if stack[jf.Name] {
		return nil, fmt.Errorf("规则继承出现循环: %s", jf.Name)
	}
	stack[jf.Name] = true

	var rule *ResolvedRule
	if jf.Inherits != "" {
		parent, ok := r.raw[jf.Inherits]
		if !ok {
			return nil, fmt.Errorf("规则 %s 继承的基础规则 %s 不存在", jf.Name, jf.Inherits)
		}
		pr, err := r.resolve(parent, stack)
		if err != nil {
			return nil, err
		}
		rule = pr.clone()
		rule.Name = jf.Name
		rule.Parent = jf.Inherits
		if jf.Description != "" {
			rule.Description = jf.Description
		}
	} else {
		rule = &ResolvedRule{
			Name:         jf.Name,
			Groups:       []*Group{},
			Runes:        map[rune]*RuneWeight{},
			casePair:     map[rune]rune{},
			Marks:        map[rune]int{},
			Variables:    map[rune]bool{},
			Expansions:   map[string]string{},
			Contractions: map[string]*Contraction{},
			MaxLevel:     Level3,
			VariableMode: VarIgnorable,
		}
		if jf.Description != "" {
			rule.Description = jf.Description
		}
	}

	if jf.MaxLevel != nil {
		rule.MaxLevel = *jf.MaxLevel
	}
	if jf.BackwardLevel != nil {
		rule.BackwardLevel = *jf.BackwardLevel
	}
	if jf.VariableMode != "" {
		rule.VariableMode = jf.VariableMode
	}
	if jf.Numeric != nil {
		rule.Numeric = *jf.Numeric
	}

	// 基础规则：直接建组。
	if jf.Inherits == "" {
		if err := rule.appendGroups(jf.Groups); err != nil {
			return nil, err
		}
		for _, m := range jf.Marks {
			rn, err := singleRune(m.Rune)
			if err != nil {
				return nil, fmt.Errorf("规则 %s 的 mark 非法: %w", jf.Name, err)
			}
			rule.Marks[rn] = m.Sec
		}
		for _, v := range jf.Variables {
			rn, err := singleRune(v.Rune)
			if err != nil {
				return nil, fmt.Errorf("规则 %s 的 variable 非法: %w", jf.Name, err)
			}
			rule.Variables[rn] = true
		}
		for _, ex := range jf.Expansions {
			rule.Expansions[ex.Rune] = ex.Expands
		}
	} else {
		// 子规则：按差异操作修改继承来的表。
		for _, rnStr := range jf.Detach {
			if err := rule.detach(rnStr); err != nil {
				return nil, fmt.Errorf("规则 %s detach %s 失败: %w", jf.Name, rnStr, err)
			}
		}
		if jf.AddEntriesTo != nil {
			g := rule.findGroup(jf.AddEntriesTo.Group)
			if g == nil {
				return nil, fmt.Errorf("规则 %s 的 addEntriesToGroup 找不到组 %s", jf.Name, jf.AddEntriesTo.Group)
			}
			if err := rule.addEntries(g, jf.AddEntriesTo.Entries); err != nil {
				return nil, err
			}
		}
		if jf.AddAfter != nil {
			anchor := rule.findGroup(jf.AddAfter.Anchor)
			if anchor == nil {
				return nil, fmt.Errorf("规则 %s 的 addAfter 找不到锚点组 %s", jf.Name, jf.AddAfter.Anchor)
			}
			idx := rule.groupIndex(anchor)
			groups := make([]*Group, 0, len(jf.AddAfter.Groups))
			if err := rule.appendGroups(jf.AddAfter.Groups, &groups); err != nil {
				return nil, err
			}
			rule.Groups = append(rule.Groups[:idx+1], append(groups, rule.Groups[idx+1:]...)...)
		}
		for _, c := range jf.Contractions {
			if _, ok := rule.Contractions[c.Text]; ok {
				return nil, fmt.Errorf("规则 %s 的收缩 %s 重复", jf.Name, c.Text)
			}
			anchor := rule.findGroup(c.After)
			if anchor == nil {
				return nil, fmt.Errorf("规则 %s 的收缩 %s 找不到锚点 %s", jf.Name, c.Text, c.After)
			}
			text := []rune(c.Text)
			if len(text) == 0 {
				return nil, fmt.Errorf("规则 %s 的收缩文本为空", jf.Name)
			}
			rule.Contractions[c.Text] = &Contraction{
				Text:  text,
				After: anchor,
				Upper: c.Upper,
			}
		}
		for _, rnStr := range jf.RemoveExpansions {
			delete(rule.Expansions, rnStr)
		}
		for _, ex := range jf.Expansions {
			rule.Expansions[ex.Rune] = ex.Expands
		}
	}

	if err := rule.rebuildPrimary(); err != nil {
		return nil, err
	}
	r.rules[jf.Name] = rule
	delete(stack, jf.Name)
	return rule, nil
}

func singleRune(s string) (rune, error) {
	rs := []rune(s)
	if len(rs) != 1 {
		return 0, fmt.Errorf("%q 不是单个字符", s)
	}
	return rs[0], nil
}
