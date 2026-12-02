// Package webdb 提供排序规则子系统的网页界面：
// 两字符串分级比较、索引规则一览、SQL 控制台。
package webdb

import (
	"embed"
	"encoding/json"
	"net/http"

	"curlingdb/internal/collate"
	"curlingdb/internal/db"
)

//go:embed static/*
var staticFS embed.FS

// Server 持有数据库与规则注册表。
type Server struct {
	DB  *db.Database
	Reg *collate.Registry
}

// New 构建网页服务。
func New(d *db.Database) *Server {
	return &Server{DB: d, Reg: d.Registry()}
}

// Handler 注册全部路由。
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.Handle("GET /static/", http.FileServerFS(staticFS))
	mux.HandleFunc("GET /", s.handleIndex)
	mux.HandleFunc("GET /api/rules", s.handleRules)
	mux.HandleFunc("POST /api/compare", s.handleCompare)
	mux.HandleFunc("GET /api/indexes", s.handleIndexes)
	mux.HandleFunc("POST /api/sql", s.handleSQL)
	return mux
}

func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	data, err := staticFS.ReadFile("static/index.html")
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write(data)
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
}

func writeErr(w http.ResponseWriter, status int, err error) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
}

// RuleInfo 是网页展示的规则元信息。
type RuleInfo struct {
	Name          string `json:"name"`
	Parent        string `json:"parent"`
	Description   string `json:"description"`
	MaxLevel      int    `json:"maxLevel"`
	BackwardLevel int    `json:"backwardLevel"`
	Numeric       bool   `json:"numeric"`
	VariableMode  string `json:"variableMode"`
	Groups        int    `json:"groups"`
	Contractions  int    `json:"contractions"`
	Expansions    int    `json:"expansions"`
}

func (s *Server) handleRules(w http.ResponseWriter, r *http.Request) {
	var infos []RuleInfo
	for _, name := range s.Reg.Names() {
		rule, err := s.Reg.Get(name)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
		infos = append(infos, RuleInfo{
			Name: rule.Name, Parent: rule.Parent, Description: rule.Description,
			MaxLevel: rule.MaxLevel, BackwardLevel: rule.BackwardLevel,
			Numeric: rule.Numeric, VariableMode: rule.VariableMode,
			Groups: len(rule.Groups), Contractions: len(rule.Contractions),
			Expansions: len(rule.Expansions),
		})
	}
	writeJSON(w, infos)
}

// CompareRequest 是两字符串比较请求。
type CompareRequest struct {
	A       string `json:"a"`
	B       string `json:"b"`
	Rule    string `json:"rule"`
	Numeric bool   `json:"numeric"`
}

// LevelResult 是某一级的比较结果。
type LevelResult struct {
	Level int    `json:"level"`
	Name  string `json:"name"`
	Cmp   int    `json:"cmp"` // 该级别单独比较：-1/0/1
	Equal bool   `json:"equal"`
}

// CompareResponse 是分级比较响应。
type CompareResponse struct {
	Cmp       int           `json:"cmp"`
	DiffLevel int           `json:"diffLevel"`
	Levels    []LevelResult `json:"levels"`
	Summary   string        `json:"summary"`
}

var levelNames = map[int]string{
	1: "第一级·基础字母",
	2: "第二级·附加符号",
	3: "第三级·大小写",
	4: "第四级·标点空格",
}

func (s *Server) handleCompare(w http.ResponseWriter, r *http.Request) {
	var req CompareRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	rule, err := s.Reg.Get(req.Rule)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	c := collate.New(rule, req.Numeric)
	cmp, diffLevel := c.CompareDetail(req.A, req.B)
	resp := CompareResponse{Cmp: cmp, DiffLevel: diffLevel}
	for _, lvl := range c.ActiveLevels() {
		lc := c.WithMaxLevel(lvl)
		// 该级别的“边际”结果：截断到本级与截断到上一级之间的差异。
		prev := 0
		if lvl > 1 {
			prev = c.WithMaxLevel(lvl-1).Compare(req.A, req.B)
		}
		cur := lc.Compare(req.A, req.B)
		levelCmp := 0
		if prev == 0 {
			levelCmp = cur // 上一级相等时，本级的结果就是本级的贡献
		}
		resp.Levels = append(resp.Levels, LevelResult{
			Level: lvl, Name: levelNames[lvl], Cmp: levelCmp, Equal: levelCmp == 0,
		})
	}
	switch {
	case cmp == 0:
		resp.Summary = "两段文字在该规则下排序完全相等"
	case diffLevel == 4:
		resp.Summary = "字母层面完全相同，差异只在标点/空格的位置或种类"
	default:
		resp.Summary = "第一个差异出现在" + levelNames[diffLevel]
	}
	writeJSON(w, resp)
}

// IndexInfo 是索引展示信息。
type IndexInfo struct {
	Table   string `json:"table"`
	Index   string `json:"index"`
	Column  string `json:"column"`
	Collate string `json:"collate"`
	Numeric bool   `json:"numeric"`
	Entries int    `json:"entries"`
}

func (s *Server) handleIndexes(w http.ResponseWriter, r *http.Request) {
	var infos []IndexInfo
	for _, name := range s.DB.TableNames() {
		t, err := s.DB.GetTable(name)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
		for _, idx := range t.Indexes() {
			infos = append(infos, IndexInfo{
				Table: t.Name, Index: idx.Name, Column: idx.Column,
				Collate: idx.Collate, Numeric: idx.Numeric, Entries: idx.EntryCount(),
			})
		}
	}
	writeJSON(w, infos)
}

// SQLRequest 是 SQL 控制台请求。
type SQLRequest struct {
	SQL string `json:"sql"`
}

// SQLResponse 是 SQL 执行响应。
type SQLResponse struct {
	Notice  string     `json:"notice,omitempty"`
	Columns []string   `json:"columns,omitempty"`
	Rows    [][]string `json:"rows,omitempty"`
}

func (s *Server) handleSQL(w http.ResponseWriter, r *http.Request) {
	var req SQLRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	rs, err := s.DB.Exec(req.SQL)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, SQLResponse{Notice: rs.Notice, Columns: rs.Columns, Rows: rs.Rows})
}
