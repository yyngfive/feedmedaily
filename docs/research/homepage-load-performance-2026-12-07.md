# FeedMeDaily 0.8.0 首页加载性能

核验日期 2026-12-07。使用本机已运行的 Windows 安装版、同一份论文库和临时 Chrome 浏览器配置。版本间只对照后端报告构建与编码，两版读取同一份临时 SQLite 快照。结果只记录数量、字节数和耗时。

## 结论

首页等待主要来自 `/api/report/latest`。即使当前筛选没有匹配论文，前端也要等 Go 从 SQLite 组装 40,886 篇论文、返回约 125 MB JSON，再在浏览器完成解析和筛选。0.8.0 的索引优化使整库报告构建中位数缩短约 115 ms，仍然保留整库读取的成本。

保留 Go、SQLite 和现有 Virtuoso 列表。优先让首页由服务端按当前筛选查询一页轻量卡片，再按选中文章读取摘要和完整详情。开源项目中，Datasette 最适合参考分页 API，SQLite 官方工具可以直接验证查询和索引。对临时快照加实验索引后，简化的 50 条首屏查询从约 224 ms 降至 2 ms 以内。

## 实测

| 场景 | 结果 | 采样范围 |
| --- | --- | --- |
| 本机报告 API | 首字节 1.26–1.39 秒，响应 124,791,710 字节，未压缩 | Node，串行 3 次 |
| 首页默认 Direct、未读、最近 30 天 | 页面外壳 0.03–0.12 秒，空结果约 2.19–2.76 秒 | 已运行 daemon，Chrome 新配置首次导航和 2 次再次导航 |
| 加载期间切到 All，其余筛选相同 | 首批卡片约 2.57–2.85 秒，实际挂载 5 张卡片 | Chrome，3 次，使用同一论文库 |
| 0.7.2 → 0.8.0 报告构建 | 中位数 1,197 → 1,082 ms | 同一 SQLite 快照，直接调用各版本 `BuildLatestReport`，各 3 次 |
| 0.7.2 → 0.8.0 JSON 编码 | 中位数 218 → 221 ms | 报告编码写入 `io.Discard`，不计 HTTP、浏览器及 HTTP 层主题补充 |
| 轻量 SQL 投影 | 0.21 秒选出 50 行，投影 JSON 约 24 KB；默认窗口的未读相关性计数样例约 0.23 秒 | 同一库只读查询，All、未读、最近 30 天，SQLite CLI |

报告字段中，纯文本摘要、摘要 HTML 与图片描述合计约 69 MB，占响应的 55%。干净浏览器配置里的默认视图没有 Direct 论文，All 视图有约 5,400 篇匹配。默认空状态和有论文的视图分别测量，两者都收到了同样大小的报告。首屏结果时间取卡片或空状态进入 DOM 后的两次 `requestAnimationFrame`，用于近似首次可见时间。

可用下列命令复查报告接口耗时和体积。首次运行观察到 HTTP 200、首字节 1.36 秒、完整响应 1.55 秒、约 125 MB。

```powershell
curl.exe --disable --noproxy '*' -sS -o NUL -w 'http=%{http_code} ttfb=%{time_starttransfer}s total=%{time_total}s bytes=%{size_download}' 'http://127.0.0.1:8000/api/report/latest'
```

轻量 SQL 样例读取标题、译名、期刊、作者、日期、相关性和置信度。它未实现卡片所需的全部主题、期刊规范名、反馈字段及侧栏聚合，也未接入浏览器。样例只验证缩小查询和响应的可行性。托盘启动、daemon 冷启动、后台同步期间的并发负载和改造后的端到端时间仍需单独测量。

## 当前路径

1. React 先读取当前 Profile，随后并行请求报告和订阅。Admin 也并行发起多项初始化请求。实测 Profile 和订阅请求各约数毫秒，前端外壳已经能快速显示。报告是阅读结果的主要等待路径。 [启动编排](../../web/src/app/useAppData.ts#L181) · [报告客户端](../../web/src/api/client.ts#L104)
2. Go 使用共享 SQLite 读连接。0.8.0 用已有索引定位每篇论文的最新分类和报告更新时间，但 SQL 仍返回全库已分类论文及富字段，并逐篇解析元数据、计算规范期刊名、装配反馈与 Zotero 状态。API 再汇总主题并编码 JSON。 [架构](../../ARCHITECTURE.md#L26) · [API](../../internal/api/app_handlers.go#L18) · [SQL 与行组装](../../internal/store/sqlite/report.go#L73)
3. 浏览器收到整个报告后才做筛选、排序和计数。空搜索也会对每篇论文拼接并小写化标题、摘要、作者和反馈备注。Virtuoso 已限制同时挂载的卡片数量，分页需要缩小它接收的数据集合。 [筛选](../../web/src/features/review/useReviewWorkspace.ts#L37) · [默认状态](../../web/src/app/useAppState.ts#L79) · [虚拟列表](../../web/src/features/review/PaperListSection.tsx#L209)

## 实施优先级

### 1. 首屏数据按需读取

- 首次请求按现有相关性、已读、日期和排序取 30–50 张卡片。SQL 直接投影卡片字段，跳过摘要、摘要 HTML、图片描述和 `raw_json`。右侧仅请求当前选中文章的详情，快速切换选择时取消或丢弃过期请求。
- 后续页使用稳定游标。默认按文章日期排序，缺失时回退首次发现日期，再用首次发现时间和论文 ID 打破平局。针对常用筛选和排序用 `EXPLAIN QUERY PLAN` 验证索引及排序代价，滚动到末尾时复用 Virtuoso 的 `endReached`。 [SQLite 游标分页](https://www.sqlite.org/rowvalue.html#scrolling_window_queries) · [查询计划](https://www.sqlite.org/eqp.html) · [Virtuoso](https://virtuoso.dev/react-virtuoso/virtuoso/endless-scrolling/)
- 将筛选范围传给服务端，保持搜索遍历完整库、期刊选项和主题计数口径。相关性标签计数仍需先应用主题等其他筛选。将两种批量已读的操作范围与分页解耦，按当前筛选或选中项之前的排序范围计算。补测同步或已读操作夹在两页之间时的顺序、重复项及失效处理。 [计数和批量已读](../../web/src/features/review/useReviewWorkspace.ts#L103)

### 2. 减少启动任务和重复刷新

- 空搜索跳过摘要等字段的字符串拼接，存在搜索词时先做廉价筛选。用按需加载拆分 Admin、期刊目录及 Profile 差异视图，并将非关键 Admin 初始化推迟到打开面板或首屏完成以后。保留首页依赖的实际作业状态入口。 [React lazy](https://react.dev/reference/react/lazy) · [Vite 构建优化](https://vite.dev/guide/features.html#build-optimizations)
- 首屏接口确定后，可以保留上一次轻量列表并在后台更新，从而减少反复进入的等待。缓存按筛选和数据修订号管理，写入已读、分类、反馈、Zotero 状态或 Profile 后要失效。当前更新时间只来自论文检查时间，覆盖不了这些变化。 [报告更新时间](../../internal/store/sqlite/report.go#L36)
- 搜索若仍慢，在保持原有子串搜索、中文和短查询测试的前提下评估 SQLite FTS5 trigram。全文索引增加写入和迁移成本，其 `MATCH` 对少于三个 Unicode 字符的子串需要回退。压缩整库报告主要节省传输，报告构建和解析依然发生，本机回环还会增加压缩 CPU 开销。 [SQLite FTS5 trigram](https://www.sqlite.org/fts5.html#the_trigram_tokenizer)

## GitHub 上的开源数据库项目

| 项目 | 能解决的具体问题 | 对 FeedMeDaily 的取舍 |
| --- | --- | --- |
| [SQLite 官方仓库](https://github.com/sqlite/sqlite) | 表达式索引、部分索引和 FTS5 可用于本地筛选、稳定排序和全文索引。CLI 的 `.expert` 提供实验性索引建议，`EXPLAIN QUERY PLAN` 核对最终执行路径。 [表达式索引](https://www.sqlite.org/expridx.html) · [部分索引](https://www.sqlite.org/partialindex.html) · [SQLite Expert](https://www.sqlite.org/cli.html#index_recommendations_sqlite_expert) | **直接使用现有依赖。** 现有 Go 驱动 [modernc.org/sqlite](https://github.com/modernc-org/sqlite) 已能跑这两类方案。从带正确索引的列表 SQL 开始，全文索引根据搜索实测再加。 |
| [Datasette](https://github.com/simonw/datasette) | 把 SQLite 表暴露为可选列、筛选、排序、游标分页的 JSON API。支持可选总数与分组计数。 [JSON API](https://docs.datasette.io/en/stable/json_api.html#special-table-arguments) | **最贴合的 API 参考。** 可用来探索只读测试库。应用内沿用现有 Go API，把卡片查询、计数和详情的边界借过来。 |
| [sqlc](https://github.com/sqlc-dev/sqlc) / [Jet](https://github.com/go-jet/jet) | sqlc 支持从 SQLite SQL 生成类型化 Go 参数、结果与调用函数。Jet 支持 SQLite，能用类型化 builder 组合多个可选条件，并映射查询结果。 [sqlc SQLite 教程](https://github.com/sqlc-dev/sqlc/blob/main/docs/tutorials/getting-started-sqlite.md) · [Jet 动态条件](https://github.com/go-jet/jet/wiki/FAQ#how-to-construct-dynamic-condition) | SQL 固定、重复扫描映射增多时可评估 sqlc。动态筛选和排序组合明显变复杂时可评估 Jet。性能取决于实际 SQL、索引与返回字段，第一版列表可以用现有 `database/sql`。 |
| [Bleve](https://github.com/blevesearch/bleve) | Go 进程内全文索引，支持模糊匹配、BM25、CJK 分析器和查询分组。 | 有模糊匹配、语言分析或搜索排名需求时值得评估。接入要维护独立索引，以及同步、删除、备份恢复后的重建。当前搜索先验证 SQLite FTS5。 |
| [ncruces/go-sqlite3](https://github.com/ncruces/go-sqlite3) / [mattn/go-sqlite3](https://github.com/mattn/go-sqlite3) | 可对比的 Go SQLite 驱动。前者免 CGO 并测试 Windows；后者依赖 CGO 和 GCC。 [mattn 安装要求](https://github.com/mattn/go-sqlite3#installation) | 只有新查询仍明显受 SQLite 扫描或驱动影响时，才用同 SQL、同数据和 Windows 打包环境做对照。 |

相近的整栈项目还有 [PocketBase](https://github.com/pocketbase/pocketbase)，它有筛选、排序、字段裁剪和可跳过总数的记录 API，适合做接口参考。引入完整平台还要适配它的集合模型和规则体系。 [PocketBase 记录 API](https://pocketbase.io/docs/api-records/#listsearch-records)

### 用现有依赖验证的两点

- **日期排序索引。** 以实际库的临时快照测试 All、未读、最近 30 天。简化查询在核对最新分类后按有效日期、首次发现时间及 ID 取前 50 条。现有索引下，SQLite 扫描论文表并建立临时排序 B-tree，3 次耗时为 221、225、224 ms。`.expert` 对单表简化查询未给出新的索引建议。给日期回退表达式加匹配未读谓词的部分索引后，执行计划改为索引范围查找，三次均不超过 2 ms，且 50 个 ID 及顺序完全一致。该实验只测标题投影和最新分类连接，未包含完整卡片、侧栏计数和浏览器。正式加索引前应核对日期语义及批量同步写入成本。
- **中文短查询。** 用仓库锁定的 `modernc.org/sqlite v1.50.1` 启动内存数据库，确认 SQLite 3.53.1 支持 FTS5 trigram。合成数据中，`MATCH` 能找到三个汉字的词，两个汉字的词需用 `LIKE` 等路径回退。 [FTS5 trigram](https://www.sqlite.org/fts5.html#the_trigram_tokenizer)

FreshRSS 的兼容 API 仍可作业务参考。它有 continuation ID、数量限制，以及按 ID 单独取内容的路径。 [FreshRSS 源码](https://github.com/FreshRSS/FreshRSS/blob/edge/p/api/greader.php)

首轮验收建议用同一份约 4 万篇论文的库、相同筛选和排序，把已运行 daemon 的首页结果时间压到 500 ms 左右，列表响应控制在 100 KB 内。以上是暂定目标，需以接入完整计数与详情后的端到端测量复核。

## 首屏优化后的浏览器复测

本轮验收以导航到首张论文卡片或空状态文字出现小于 1 秒为准。隔离运行候选构建，使用安装版论文库的快照，并与同机已运行的 0.8.0 安装版对照。两种筛选状态各跑 3 次，Chrome 首次使用临时配置，后续在相同配置中重新导航。

| 场景 | 0.8.0 | 候选构建 |
| --- | ---: | ---: |
| 默认 Direct，显示空状态 | 2.27–2.42 秒 | 0.42–0.47 秒 |
| 打开期间切到 All，显示首批卡片 | 2.39–2.49 秒 | 0.46–0.52 秒 |
| 首屏报告响应 | 约 125 MB | 约 233 KB |

候选版本先发送默认时间及已读筛选下每种相关性最多 40 篇论文及准确计数。响应包含首批论文详情，完整报告继续在后台读取，提供全库筛选和写入操作。表中耗时从浏览器页面导航开始，未包含托盘、浏览器进程或后端服务冷启动。

另一次浏览器复测中，提前输入搜索词会等待完整报告并显示正确的空结果。All 标签的 5388 条匹配计数在后台加载前后一致，批量已读按钮在完整范围就绪后启用。
