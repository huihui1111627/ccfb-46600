// Command curlingdb 启动多语言排序规则演示数据库与网页。
// 规则目录可用 -rules 覆盖，默认使用仓库内置的 config/rules。
package main

import (
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"

	"curlingdb/internal/collate"
	"curlingdb/internal/db"
	"curlingdb/internal/webdb"
)

func main() {
	rulesDir := flag.String("rules", defaultRulesDir(), "排序规则配置目录（本地 JSON，不依赖系统 locale）")
	addr := flag.String("addr", ":8080", "网页监听地址")
	flag.Parse()

	reg, err := collate.LoadDir(*rulesDir)
	if err != nil {
		log.Fatalf("加载排序规则失败: %v", err)
	}
	log.Printf("已加载 %d 条排序规则: %v", len(reg.Names()), reg.Names())

	d := db.New(reg)
	if err := seed(d); err != nil {
		log.Fatalf("播种示例数据失败: %v", err)
	}

	srv := webdb.New(d)
	log.Printf("网页已启动: http://localhost%s", *addr)
	log.Printf("（在网页的 SQL 控制台里可以建表、建索引和查询）")
	if err := http.ListenAndServe(*addr, srv.Handler()); err != nil {
		log.Fatal(err)
	}
}

func defaultRulesDir() string {
	// 优先用工作目录下的 config/rules，便于开发；其次用可执行文件旁的目录。
	if _, err := os.Stat(filepath.Join("config", "rules")); err == nil {
		return filepath.Join("config", "rules")
	}
	exe, err := os.Executable()
	if err == nil {
		return filepath.Join(filepath.Dir(exe), "config", "rules")
	}
	return filepath.Join("config", "rules")
}

// seed 建立冰壶馆报名表并为同一列建多条不同规则的索引，
// 直观展示“同一批姓名在不同语言规则下顺序不同、索引互不丢行”。
func seed(d *db.Database) error {
	stmts := []string{
		"CREATE TABLE athletes (id INT, country TEXT COLLATE base, name TEXT COLLATE base)",
		// 同一姓名列上按各语言规则分别建索引，网页可直接看到每个索引用的规则。
		"CREATE INDEX ix_name_de        ON athletes (name) COLLATE de",
		"CREATE INDEX ix_name_de_phone  ON athletes (name) COLLATE de_phone",
		"CREATE INDEX ix_name_sv        ON athletes (name) COLLATE sv",
		"CREATE INDEX ix_name_no        ON athletes (name) COLLATE no",
		"CREATE INDEX ix_name_fr        ON athletes (name) COLLATE fr",
		"CREATE INDEX ix_name_es_old    ON athletes (name) COLLATE es_old",
		"CREATE INDEX ix_name_es_new    ON athletes (name) COLLATE es_new",
		"CREATE INDEX ix_name_cs        ON athletes (name) COLLATE cs",
		"CREATE INDEX ix_name_ja        ON athletes (name) COLLATE ja",
		"CREATE INDEX ix_name_zh        ON athletes (name) COLLATE zh",
		"CREATE INDEX ix_name_ci        ON athletes (name) COLLATE ci",
		// 场次表：演示按列开启数字按数值大小排。
		"CREATE TABLE games (id INT, label TEXT COLLATE base NUMERIC)",
		"CREATE INDEX ix_games_label ON games (label) COLLATE base NUMERIC",
	}
	for _, q := range stmts {
		if _, err := d.Exec(q); err != nil {
			return fmt.Errorf("初始化语句 %q 失败: %w", q, err)
		}
	}

	athletes := []struct{ country, name string }{
		{"SE", "Andersson"}, {"SE", "Ängström"}, {"SE", "Åkesson"}, {"SE", "Öberg"},
		{"SE", "Björk"}, {"SE", "Wallenberg"}, {"SE", "Strömberg"},
		{"NO", "Hansen"}, {"NO", "Bjørnstad"}, {"NO", "Ålesund"}, {"NO", "Ægirsson"},
		{"NO", "Sørensen"}, {"NO", "Østby"}, {"NO", "Nygård"},
		{"DE", "Müller"}, {"DE", "Schmidt"}, {"DE", "Strauß"}, {"DE", "Größe"},
		{"DE", "Schröder"}, {"DE", "Bäcker"}, {"DE", "Köhler"}, {"DE", "Weiß"},
		{"FR", "Côté"}, {"FR", "Lefèvre"}, {"FR", "Chloé"}, {"FR", "Élodie"},
		{"FR", "Gaëlle"}, {"FR", "Noël"}, {"FR", "Renée"}, {"FR", "Thérèse"},
		{"ES", "Chico"}, {"ES", "Chávez"}, {"ES", "Llamas"}, {"ES", "Llobet"},
		{"ES", "Muñoz"}, {"ES", "Ñandú"}, {"ES", "Llorente"}, {"ES", "Chacón"},
		{"CZ", "Čech"}, {"CZ", "Chalupa"}, {"CZ", "Šimek"}, {"CZ", "Žižka"}, {"CZ", "Řehák"},
		{"JP", "やまだ"}, {"JP", "タナカ"}, {"JP", "さとう"}, {"JP", "サトウ"},
		{"JP", "カワムラ"}, {"JP", "わたなべ"}, {"JP", "イトウ"},
		{"CN", "王楠"}, {"CN", "李娜"}, {"CN", "张伟"}, {"CN", "高山"},
		{"CN", "林川"}, {"CN", "山田"}, {"CN", "小川"}, {"CN", "南方"},
	}
	for i, a := range athletes {
		q := fmt.Sprintf("INSERT INTO athletes VALUES (%d, '%s', '%s')", i, a.country, a.name)
		if _, err := d.Exec(q); err != nil {
			return err
		}
	}

	for i := 1; i <= 12; i++ {
		q := fmt.Sprintf("INSERT INTO games VALUES (%d, '第%d局')", i, i)
		if _, err := d.Exec(q); err != nil {
			return err
		}
	}
	return nil
}
