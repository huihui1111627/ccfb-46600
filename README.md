# 冰壶馆多语言排序规则子系统

一个用 Go 实现的教学型内存小数据库，核心是**不依赖操作系统区域设置**的多级权重字符串排序
（collation）子系统。规则全部来自本地 JSON 配置文件，覆盖瑞典语、挪威语、德语、法语、
西班牙语（新旧两套）、捷克语、日语、中文等。

## 要解决的问题

- 姓名含带符号字母（`ä ö ü å æ ø č š ñ ß`）、日文假名、中文，前台按姓名查人时
  少输一个变音符号或大小写不一致就查不到。
- 各语言对同一组字母的先后约定不同，打印的出场名单顺序和各国领队排的对不上。
- 系统升级后旧姓名索引查出的人变少。

## 目录结构

```
config/rules/          本地排序规则（JSON），语言规则在基础规则上只写差异部分
internal/collate/      规则加载、多级权重、比较、排序键、前缀/LIKE 模式匹配
internal/db/           内存表 + 排序键索引 + 最小 SQL 方言（建表/建索引/查询）
internal/gentest/      固定种子的多语言姓名数据生成器
internal/webdb/        嵌入静态资源的网页（比较器、索引规则一览、SQL 控制台）
cmd/curlingdb/         启动入口
```

## 运行

```bash
go run ./cmd/curlingdb            # 默认 :8080，规则取 ./config/rules
go run ./cmd/curlingdb -addr :8099 -rules ./config/rules
```

打开 http://localhost:8080 ：

1. **两段文字分级比较**：选规则（可开 NUMERIC），看 A/B 谁大谁小、第一个差异出现在第几级。
2. **索引与规则一览**：每个索引绑定哪条规则、条目数；全部规则的继承关系与关键参数。
3. **SQL 控制台**：建表、建索引、查询；`EXPLAIN` 能看到前缀 LIKE 是否走了索引。

## 七个需求点的落点

| # | 需求 | 实现 |
|---|------|------|
| 1 | 多级权重，先比完整个串的第一级再比第二级；有的语言第二级从末尾往前比 | `collator.go` 的 `flatten`/`levelRows`，规则字段 `backwardLevel`（fr=2） |
| 2 | 同组字母各语言先后不同；规则可在基础规则上只写差异 | JSON 的 `inherits`/`detach`/`addAfter`/`addEntriesToGroup`，见 sv/no/de_phone |
| 3 | 两字母当一个字母、或一字母当两个字母 | `contractions`（es 的 ch/ll、cs 的 ch）与 `expansions`（de_phone 的 ß→ss、base 的 æ→ae） |
| 4 | 同一语言新旧两套规则，按列选用 | `es_old`/`es_new`；建表或建索引时 `COLLATE es_old` 选用 |
| 5 | 数字按数值大小排（第2局 < 第10局），按列打开 | 列/索引的 `NUMERIC`，数字段用「位数前缀+数字」二级权重实现零填充比较 |
| 6 | 忽略大小写/附加符号的前缀模糊查询也能用索引，结果与逐行比较一致 | `ci` 规则 + `PrefixKeyRange` 键区间扫描取候选，再用同一套 `StartsWith` 逐行终判 |
| 7 | 标点空格第一级可忽略，其他级别全相等后才参与 | `variableMode=ignorable`，独立第四级 L4 按元素位置对齐比较 |

## 排序键与索引

每个字符（或收缩/展开后的排序元素）被翻译成多级权重。排序键把各级别权重分段编码为
保持字典序的字节串，因此 `SortKey(a) < SortKey(b)` 当且仅当 `Compare(a,b) < 0`。
索引就是按键排序的 `(key, rowID)` 数组，前缀查询用键区间做二分范围扫描。

关键正确性约束：**索引只负责缩小候选集，命中与否始终由与暴力路径相同的
`StartsWith`/`Like` 逐行判定**，因此索引结果与全表扫描必然一致。

## SQL 方言示例

```sql
CREATE TABLE athletes (id INT, country TEXT, name TEXT COLLATE base);
CREATE INDEX ix_sv ON athletes (name) COLLATE sv;
INSERT INTO athletes VALUES (0, 'SE', 'Björk');

SELECT name FROM athletes ORDER BY name COLLATE sv;
SELECT name FROM athletes WHERE name LIKE 'bjork%' COLLATE ci;   -- 命中 Björk
EXPLAIN SELECT name FROM athletes WHERE name LIKE 'bjork%' COLLATE ci;  -- 显示索引范围扫描
SELECT name, COUNT(*) FROM athletes GROUP BY name COLLATE de;
SELECT label FROM games ORDER BY label NUMERIC;                  -- 第2局 在 第10局 前
SHOW INDEX FROM athletes;
```

## 自测

```bash
go test ./...          # 全部对照测试
go test -race ./...    # 带竞态检测
```

`internal/db/crossvalidate_test.go` 是验收主测试：

- 用**固定种子**（20261203）生成 363 个多语言字符串与 667 个前缀，可复现、与机器 locale 无关。
- 对**每条规则 × NUMERIC 开/关**：
  - 全语料两两对照，排序键字节序方向必须与逐对 `Compare` 完全一致；
  - 数据库 `OrderBy`/`GroupBy`（含按 1..N 级截断的 `OrderByLevel`/`GroupByLevel`）
    与独立的暴力逐行比较结果逐条相等；
  - 每个前缀的**索引查询**集合与全表 `StartsWith` 扫描集合相等，且所有命中键都落在键区间内；
  - `LIKE '前缀%'` 与前缀扫描集合一致。
- 另有跨规则差异测试（de/de_phone、es 新旧、sv/no）、索引三条建索引路径不丢行测试、
  L4 标点、反向二级、收缩/展开等专项测试。
