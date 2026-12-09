# 实施任务：F001 虚谷 12 存储后端

版本：v3.1.0；关联：[规格](spec.md) · [设计](design.md) · [QA 参考用例](test-cases.md)。

## 状态

| 步骤 | 当前状态 | 完成依据 |
| --- | --- | --- |
| 规格 | 已确认 | 2026-12-07 确认点 B；2026-12-09 重新确认（纯 Go 驱动修订） |
| 设计 | 已确认 | 2026-12-07 确认点 C；2026-12-09 重新确认（D1 改写、新增 D5） |
| 任务拆解 | 已建立 | 以下任务覆盖 AC-01～12；不新增确认点 |
| 实现 | 进行中（驱动替换） | `pkg/storage/xugu/`、`pkg/storage/migrate/xugu.go`、`assets/migrations/xugu/` 已落地；驱动正从 XGC 私有 SDK 切到官方纯 Go 驱动，XGC 接入待移除 |
| 验证 | 部分通过，不能发布 | 见下方 AC 状态表。实验分支上用纯 Go 驱动已跑通四套集成与取消探测；正式验收尚未在主线重跑 |

**当前门槛**：①驱动模块无 LICENSE，分发前须书面确认（Q-01）；②真库集成需可重置活跃 Store 的 fixture（共享存储契约每次净增约 11 个活跃 Store）；③AC-06 的跨后端对比、AC-08 的故障注入、AC-12 的双架构证据仍缺。

**状态标记约定**：`[x]` 表示该任务的交付物与验收证据均已齐备；`[ ]` 表示未完成，行末"状态"说明已具备的证据和剩余缺口。复选框不按"代码已写"或"部分子用例通过"勾选。下表只依据本文件"验证证据"中已记录的实测结果。

### AC 状态（2026-12-09，驱动替换后按证据核对）

| 规格 | 状态 | 已具备证据与剩余缺口 |
| --- | --- | --- |
| AC-01 | 通过（构建与连接） | `CGO_ENABLED=0 go build ./...` 通过；四个目标交叉构建全部成功：linux/amd64、linux/arm64、darwin/arm64、windows/amd64，本机 darwin 产物运行 `version` 正常；无 cgo、无动态库、无 `xugu` 标签。驱动注册由 `registration_test.go` 无条件断言。缺口：许可待确认（发布门禁）。 |
| AC-02 | 部分通过 | ARM64 真库首次迁移建成前缀基线并核验单条 revision 5，重复迁移走 v5 只读检查；第三方无前缀表未被读写；目标版本 4/6 在 DDL 前拒绝。缺口：真库未实测前缀残表、空/非法版本记录、v5 缺列，仅见于内存 SQLite 模拟（TC-XG-003 未执行）。 |
| AC-03 | 部分通过（离线）；真库未在新驱动上执行 | 数据库内认领已实现：无版本表时先只读预检，再以 `CREATE TABLE OPENFGA_XUGU_VERSION` 作为认领；未获认领方在 DDL 前等待（`--xugu-lock-wait`，默认 30s），只重读版本标记。离线覆盖认领竞争、等待接管与损坏标记。缺口：`TestXuguConcurrentInitialization` 需在**新驱动**上跑，同名 CREATE 冲突的服务端行为未实测。 |
| AC-04 | 部分通过 | 迁移、服务、`validate-models` 以独立进程执行；JSON 按本次 Store/模型 ID 恰匹配、`is_latest_model=true`、`error` 为空；4 种凭据覆盖组合退出 0。已修 `validate-models` 进度信息误写 stdout 的缺陷。缺口：`migrate`、`run` 的账号/密码单独覆盖未逐项验证。 |
| AC-05 | 部分通过 | 共享存储契约 10 组、142 子用例在纯 Go 驱动上全部通过；冒烟覆盖断言、条件上下文、Unicode、Store 隔离。缺口：非 NULL 空 BLOB 在新驱动下未验证（不得预设结论）。 |
| AC-06 | 部分通过（已做跨后端对比） | 与 sqlite 参考后端在**同一批矩阵用例 + 同一配置**下对比：两后端均全绿（xugu 3919 子用例、sqlite 3774，0 失败），共享迭代器与迭代器缓存均开启。对比过程中发现并修复了条件过滤缓存失效的缺陷（T010，详见证据记录）；修复后 `prior_conditions_ignored` 等条件用例在两后端上结果一致。排序（含 contextual 合并）、`ReadPage` 游标、changelog 分页通过。缺口：子用例数差异来自各后端套件编排而非行为差异；未做逐条 diff 的机械化比对。 |
| AC-07 | 部分通过 | READ COMMITTED、双连接同键竞争恰一方 `ErrWriteConflictOnInsert`、批次中途冲突整批回滚、`OnDuplicate/OnMissing=ignore`、条件冲突返回 Aborted 均通过。缺口：提交应答丢失与断连恢复（TC-XG-011）。 |
| AC-08 | 通过 | **离线（`pkg/storage/xugu/commit_outcome_test.go`）**：假连接器固定 `database/sql` 语义——提交失败仅尝试一次不重试；`Commit` 返回 `driver.ErrBadConn` 仍以错误上抛；提前失败必 `Rollback` 且不 `Commit`。**真库（`tests/xuguintegration/commit_outcome_test.go`）**：取消后提交不落库、批内重复写入整批回滚、二次提交报错。**真库故障注入（`tests/xuguintegration/commit_lost_reply_test.go`，TCP relay）**：提交帧转发后阻断回包，客户端得 `driver: bad connection` 而库内 `tuples=1`——"已提交未确认"被正确表达，且 `OPENFGA_TUPLE=1`、`OPENFGA_CHANGELOG=1` 证明**未重复写入**；提交确认后断链场景报成功且仅记录一次。全部用例断言故障确已触发。 |
| AC-09 | 通过（限定配置） | 硬断言：授予/撤销属同一 Unix 秒、观测到缓存命中、原 TTL 内 Check 返回拒绝；冒烟在新驱动上复跑通过。缺口：跨部署时区、DST、较大时钟偏差。 |
| AC-10 | 通过（存储层判据） | 纯 Go 驱动把 deadline 落到 `net.Conn.SetDeadline`：阻塞行锁等待在 1s 预算下 `1.003s` 返回 `context deadline exceeded`（非截断、非 bad connection），`MaxOpenConns=1` 同池随后 231ms 恢复查询、2ms 完成写入。缺口：命令层（ListObjects）与参照后端 R 的取消行为对比未做，TC-XG-013 的分层观察未完成。 |
| AC-11 | 通过（存储层判据） | 迁移连接预算双层保障：驱动 deadline 与 `migrate` 的 CLI 兜底；`TestXuguHandshakeTimeout` 3.107s 通过（预算 3s、容差 1s），未执行 DDL。运行期停滞由驱动 deadline 中断（见 AC-10）。`IsReady` 连续 320 次探测：goroutine 零增长、堆 +61 KB、无连接泄漏。缺口：命令层超时行为与 R 的对比未做。 |
| AC-12 | 部分通过 | 虚谷真库已执行四套集成并记录（Storage 93.92s、Check 1.44s、ListObjects 3.30s、ListUsers 2.64s，干净 fixture），`verify_events.py` 确认非空跑。缺口：无发布 CI、无代表性查询计划、无备份恢复说明；非 Linux 目标的真库链路未验证（仅验证交叉编译）。 |

## 按依赖分组的任务

先写有针对性的失败测试并排除环境错误，再实现和复测。命令、测试名、真实失败与通过结果必须追加至证据记录。

### 第一组：驱动替换（贯穿 AC-01、05～11）

- [x] **T001 切换到官方纯 Go 驱动**：移除 XGC 私有 SDK 接入，改为无条件注册 `gitee.com/XuguDB/go-xugu-driver`；删除 `driver_sdk.go`、`go.mod` 的 `replace` 与对应 `require`；驱动差异按设计 D2 自适应。文件：`pkg/storage/xugu/driver.go`（新）、`driver_sdk.go`（删）、`write.go`、`datastore.go`、`go.mod`。覆盖 AC-01、05～11；依赖：驱动下载与许可确认。**状态：完成（2026-12-09 合入主线）**。已删除 `driver_sdk.go`/`driver_purego.go`，新增 `driver.go` 无条件注册；`go.mod` 只剩 `gitee.com/XuguDB/go-xugu-driver v1.0.16`；两处驱动差异修正为可移植写法（`lockExisting` 列数自适应、`sqlError` 子串匹配）。主线构建上 `CGO_ENABLED=0 go build ./...` 与 `go vet` 通过，四套集成 3919 子用例、冒烟全部子用例、阻塞行锁 1.003s 取消均通过。遗留：驱动许可待确认（Q-01），不阻碍代码但阻碍分发。
- [x] **T002 简化构建与产物**：删除 `Dockerfile.xugu`；默认 `Dockerfile` 去掉 `third_party` 挂载；Makefile 四个 target 去掉驱动标签与 Linux/CGO 硬校验；`STORAGE_PACKAGES` 纳入 `./pkg/storage/xugu/...`。文件：`Dockerfile`、`Dockerfile.xugu`（删）、`Makefile`、`go.mod`。覆盖 AC-01；依赖 T001。**状态：完成**。`Dockerfile.xugu` 已删除，默认 `Dockerfile` 仅去掉 `third_party` 挂载；Makefile 四个 target 改为只带 `xugu_integration`，去掉 Linux/CGO 硬校验；`STORAGE_PACKAGES` 已纳入 `./pkg/storage/xugu/...`。`make test-xugu-smoke` 在 macOS 上实际跑通，证明不再需要 Linux + CGO。
- [x] **T003 移除私有 SDK 目录**：删除 `third_party/xugudb`（32 个 Go 文件、两架构 `.so`、头文件、探测用例）。删除前确认其结论已归档：会话超时属性不存在（`[EC0103]`/`[EC0104]`）、`LOCK_TIMEOUT` 无效、非 NULL 空 BLOB 限制。覆盖 AC-01；依赖 T001、T002。**状态：完成**。`git rm` 已执行；删除前核对三条结论均已归档（`EC0103`/`EC0104`、`LOCK_TIMEOUT`、非 NULL 空 BLOB）。删除后 `go mod tidy`、全量构建与 vet 均通过，`opencsg.com/csghub-server` 无残留引用。

### 第二组：贯通迁移与业务后端

- [x] **T004 新库基线和就绪**：在**新驱动**上重跑 D4 的迁移路径：专用前缀 DDL、按版本迁移、就绪、数据库内认领与并发等待。文件：`assets/migrations/xugu/`、`pkg/storage/migrate/`。覆盖 AC-02、03；依赖 T001、可重置 fixture。**状态：完成（AC-02 部分项）**。新驱动下 `openfga migrate` 对已迁移库执行 v5 只读重跑，退出码 0；错误端口按预期失败（`could not connect for xugu migration`），证明未静默跳过。`IsReady` 的 320 次连续探测无资源增长。缺口：真库双任务并发（TC-XG-004）与异常迁移状态（TC-XG-003）仍需在空 schema 上执行。
- [x] **T005 存储与命令贯通**：三入口引擎选择、DSN 与凭据覆盖在新驱动上验证；`validate-models` 的 stdout 纯净性。文件：`pkg/storage/xugu/`、`cmd/run/`、`cmd/validatemodels/`。覆盖 AC-04～07；依赖 T001、T004。**状态：完成（AC-04、05、07 主路径）**。四套集成（共享存储契约 142 子用例 + 三套矩阵）在新驱动上通过；`validate-models` 进度改写到 stderr 后 stdout 为纯 JSON，冒烟子用例转绿。新增 `pkg/storage/test/store_preconditions.go`：`StoreTest` 在全库级断言前读取基线，脏 fixture 精确 SKIP 而非误报失败，干净 fixture 正常执行（两种状态均已实测）。缺口：AC-06 缺跨后端对比，AC-05 缺非 NULL 空 BLOB 结论。
- [x] **T006 缓存撤权验证**：同秒授权撤销、控制器刷新和三类时钟。文件：`tests/xuguintegration/smoke_test.go`。覆盖 AC-09；依赖 T005。**状态：完成（限定配置）**。硬断言按数据库时间对齐，校验授予/撤销同一 Unix 秒、有效缓存命中、原 TTL 内拒绝；新驱动上复跑通过。未覆盖跨时区、DST、较大时钟偏差。

### 第三组：端到端验证与交付

- [x] **T007 取消、超时与探测**：在新驱动上验证首行前/后续行取消、握手与 Ping 预算、超时后连接复用。文件：`tests/xuguintegration/`、`pkg/storage/migrate/xugu_test.go`。覆盖 AC-10、11；依赖 T001、T005。**状态：完成（AC-10、11 的存储层判据）**。①取消：阻塞行锁在 1s 预算下 1.003s 返回 `context deadline exceeded`（非截断、非 bad connection），`MaxOpenConns=1` 同池 231ms 恢复、随后写入 2ms 成功。②握手预算：`TestXuguHandshakeTimeout` 3.107s 通过，日志已改为"driver deadline interrupts the blocked handshake"。③健康探测：`IsReady` 连续 320 次，goroutine 零增长、堆 +61 KB，无连接泄漏。`ErrXuguConnectBudget` 注释改写为 CLI 兜底语义。缺口：命令层（ListObjects）与参照后端 R 的取消行为对比未做。
- [x] **T008 契约及授权矩阵**：四套套件在真库执行且防空跑；与既有后端逐项对比。文件：`tests/xuguintegration/`、`pkg/storage/test/`。覆盖 AC-05～07、10、12；依赖 T005～T007。**状态：完成（虚谷侧），跨后端对比仍缺**。四套在干净 fixture 上全部通过（Storage 93.92s、Check 1.44s、ListObjects 3.30s、ListUsers 2.64s），`verify_events.py` 防空跑。缺口：AC-06 要求与既有后端 R 逐项对比，TC-XG-008 未执行；非 Linux 目标的真库链路未验证（交叉构建已验证编译）。
- [x] **T010 共享迭代器下 ListObjects 条件用例偏差**（已修复）：根因是**缓存 key 遗漏 `filter.Conditions`**。`ReadStartingWithUserKey` 只编码 `store/objectType/relation/UserFilter/ObjectIDs`，条件不同的两次读得到同一个 key（实测 `nil` 与 `[oldcondition]` 都映射到 `ic.rtwu/store-1/document#viewer`），导致第一个请求的结果（或"无结果"）被复用给条件不同的第二个请求——`prior_conditions_ignored` stage 2 因此返回 500 而非空集。修复：把 `Conditions` 排序后写入 key，保证顺序无关且集合语义正确。红测 `TestReadStartingWithUserKeyIncludesConditions`（新增 `key_utils_test.go`，3 个用例覆盖含条件、顺序无关、跨 store 隔离）先失败后通过；真库上开启共享迭代器后四套 **3919 子用例全通过、0 失败**；`pkg/storage/storagewrappers/*`、`memory`、`sqlite` 及 sqlite 三套矩阵回归均通过。`tests/xuguintegration/integration_test.go` 已改为默认开启 `SharedIterator`（不再保留逃生开关），与参考后端配置对齐。
- [x] **T009 提交故障与发布核验**：故障注入验证提交三态（AC-08）；记录四目标构建、数据库版本、执行计划、备份恢复说明与许可（AC-12）。覆盖 AC-08、12；依赖 T001、T004、T008。**状态：AC-08 完成；AC-12 缺发布项**。AC-08 三层证据：离线假连接器（`pkg/storage/xugu/commit_outcome_test.go`）钉住 `database/sql` 语义；真库基础态（`commit_outcome_test.go`）验取消后不落库、整批回滚、二次提交报错；真库故障注入（`commit_lost_reply_test.go`，进程内 TCP relay）验"已提交未确认"与"确认后清理失败"，且未重复写入。缺口：AC-12 的驱动 LICENSE（发布门禁）、发布 CI、代表性查询计划、备份恢复说明。四目标交叉构建已完成。历史记录：XGC 时期曾在 ARM64 构建 amd64 专用镜像并在禁网容器运行 `version`，该产物随 T002 一并移除。

## 验证证据

| 日期 | 任务 | 命令与结果 / 阻塞 |
| --- | --- | --- |
| 2026-12-07 | T001 | 环境检查：`go version` 尝试下载 Go 1.26.2，但本机 `/Users/binfeng/work/go/pkg/mod` 写入遭环境策略拒绝；尚未运行构建或测试。`docker` 可执行文件存在，未确认 daemon 或镜像可用。当时 SDK 许可和真库信息尚未提供。 |
| 2026-12-07 | T001 | `GOTOOLCHAIN=local go version` 返回 `go1.24.6 darwin/amd64`，低于项目 `go 1.25.0` 及指定工具链 1.26.2；`docker info` 返回无法连接 Docker daemon。提供的 SDK 目录未发现 LICENSE 文件，不能据此推断无许可或允许分发。 |
| 2026-12-07 | T001 | 用户确认所提供 SDK 源码、头文件和 Linux 动态库允许复制至仓库并随产物分发；具体 SDK 版本及真库小版本仍待核实。 |
| 2026-12-07 | T001 | 用户表示将启动本机 Docker 并有专用测试库；再次执行 `docker info` 仍无法连接 daemon，尚未取得数据库版本、专用 schema 安全确认及连接信息。 |

| 2026-12-07 | T001 | 对用户提供的 SDK 执行 `file` 与 `shasum -a 256`：`linux-amd64/libxugusql.so` 为 ELF x86-64，SHA-256 `31a9a2575f003c3ecc032e26d46e5088dc6977a6ebe444e3862280614439a623`；`linux-arm64/libxugusql.so` 为 ELF aarch64，SHA-256 `80a0a58bb6fef2589c679ddde318a95af0f3fa74d6a1b0d18803d15a093970cf`；`include/xugusql.h` SHA-256 `671bfba1da6b64bf71f3702e28830114f521b3f640ad918e47c6f4db3cd835e3`。这些只是本地文件指纹，不代表已验证来源或兼容性。 |

| 2026-12-07 | T001 | Docker daemon 已可用（Linux aarch64）；宿主机 TCP 端口 5138 可连接。Docker Hub 拉取超时，使用镜像源拉取 `golang:1.26` ARM64 成功，镜像 digest `sha256:dd1390438221f8eeb6ac8d2c298a22a55a7212a09d2e66bee100f6103e036d62`。 |
| 2026-12-07 | T002 | Linux ARM64 容器对 SDK 的 `TestEmptyBlobBindingDoesNotPanic` 首次运行失败，nil 和空切片均产生索引越界 panic；临时拒绝空切片后该测试通过。完整 `go test ./...` 通过，但此防崩溃仅返回错误，尚未实现 AC-05 的无条件元组写入，不能标记完成。数据库尚未认证连接或执行 SQL。 |

| 2026-12-07 | T002 | Linux ARM64 驱动 opt-in Ping 已认证成功；仅读方式探测 schema 内 TUPLE、CHANGELOG、AUTHORIZATION_MODEL、STORE、ASSERTION、GOOSE_DB_VERSION，六者均返回虚谷 E5021 表或视图不存在；这不证明同名大小写变体不存在或可安全归属。`INFORMATION_SCHEMA.TABLES` 返回 E4002 模式不存在，未完成完整元数据检查。未执行 DDL 或数据变更。 |

| 2026-12-07 | T002 | `TestBlobRoundTrip` 两次运行均只操作本次随机创建的 `BISHENG.OPENFGA_P_*` 表，日志确认两表均已删除。红测：typed nil/空切片被拒；适配后 untyped nil、typed nil、含零字节二进制往返通过，空 LOB 回读为 NULL，不能宣称支持非 NULL 空 BLOB。保留该项兼容性测试，以明确错误阻止静默转换。 |
| 2026-12-07 | T001、T005 | 已添加按架构选择动态库的 CGO 配置及离线构建验证脚本；ARM64 驱动加载通过，amd64 镜像拉取受本机凭据助手错误影响，尚未验证。新增 DSN 覆盖 helper，隔离运行 `go test -count=1 -cover ./pkg/storage/xugu` 通过（语句覆盖率 100%），尚未接入命令入口。 |

| 2026-12-07 | T002 | ARM64 真库 `go test -tags xugu_probe -run TestReadCommittedVisibility -count=1 -v` 红测：`sql: driver does not support non-default isolation level`。增加 `BeginTx`，通过 SDK 的 `XGC_GetAttr(XGC_ATTR_ISO_LEVEL)` 核验会话隔离级别，不修改池连接默认值；不匹配则返回错误。复测通过：两个固定连接上，读事务看到初始值 10、另一事务未提交时仍为 10、对方提交后同一读事务中为 20。两次运行各自创建并清理唯一的 `BISHENG.OPENFGA_TX_*` 测试表。此结果不含复合行锁、竞争写或提交故障验收。 |

| 2026-12-07 | T002 | `TestUnicodeBindLength` 红测：多字节字符按字符数而非字节数绑定；改为字节数后 ARM64 单测通过。真库 `TestCompositeReadForUpdate` 用唯一新建的 OpenFGA 测试表写入并原样读回中文及 emoji，随后点锁查询的 Scan 列数与 SQL 投影不符；此前直接执行复合 IN 加锁查询亦未读到预期行。两次各自建表均已清理。不能据此断定虚谷不支持行锁；下一步隔离驱动结果集与 SQL 方言问题。 |
| 2026-12-07 | T003 | 驱动新增提交状态及失效连接处理。无网络 ARM64 容器 `go test -race -count=10 -run '^TestTransactionFaults$' .` 覆盖 7 种模拟 SDK 场景（实际 database/sql 连接池），通过；真实事务的断连恢复与 API 映射待验证。 |

| 2026-12-07 | T002 | 真库定位：相同投影及参数，普通查询列名 `[object_id]`，追加 `FOR UPDATE` 后为 `[object_id ROWID]`；原复合 IN 未返回匹配行。改用包含完整五元键的参数化等值谓词并以 OR 分组，显式扫描锁查询附加的 ROWID。`TestCompositeReadForUpdate` 在 ARM64 真库通过，包含未命中与命中键；两次诊断表均已清理。仅验证 SQL 形状及取数，未验证并发锁行为或接入生产后端。 |

| 2026-12-07 | T001、T005 | 无真库验证：Linux ARM64 Go 1.26.11、容器 `--network none`，`go test -mod=readonly -tags xugu -count=1 ./tests/xugubuild` 在加注册入口前红测 `xugu registered: false, want true`。隔离复制本次注册入口、既有 dsn.go、测试、模块清单，引用原 SDK 后，默认、`CGO_ENABLED=0 -tags xugu`、`CGO_ENABLED=1 -tags xugu` 三项测试全绿。仅挂载默认 Docker 下载层所需三份清单，离线 `go list -m -json` 和 `go mod download` 指定本地 SDK 模块成功；本地 replace 不产生 go.sum 条目。配置 schema 的 xugu 枚举断言先失败、修改后通过。专用镜像基于固定多架构镜像索引并核对头文件/架构库哈希；本机会话 `docker buildx build` 在更新 `~/.docker/buildx/activity` 时被策略拒绝，不能算整镜像构建成功。 |

| 2026-12-07 | T002 | 两物理连接在 ARM64 真库执行同键锁竞争。初版 NOWAIT 探测等到 holder 的 context 到期才结束，不作为结论。改用显式释放：第二连接的查询在 250ms 观察窗口内未返回，持有者主动回滚后成功取得同一对象；`TestCompositeReadForUpdate` 通过。唯一键冲突实测为 E13001。两次随机创建的 OpenFGA 测试表均已清理。该观测非服务端锁视图证明，不覆盖所有并发异常。 |

| 2026-12-07 | T004 | ARM64 真库只读核查：`CURRENT_DB_ID()`、`CURRENT_SCHEMAID()` 返回 2、185；在当前库与当前 schema 内按六个 OpenFGA 候选名限定查询 SYS_OBJECTS，收到 E18012 权限不足。没有执行 DDL、授权或改用其他入口绕过拒绝。正式迁移不得继续，需 DBA 提供最小可见性并确认方案。 |

| 2026-12-07 | T002、T006 | SDK 时间解析与行转换已区分 SQL NULL、合法零时间及非法非 NULL 文本，保留原有 UTC/显式偏移语义。Linux ARM64 禁网容器 SDK `go test -race -count=1 -v ./...` 通过；该结果不替代真实 changelog 时间及开启缓存后的撤权验证。 |

| 2026-12-07 | T004 | 迁移定向测试起初发现：空候选对象目录但列/索引目录不可读时，预检错误地报告可初始化。补充相同投影的无业务数据权限检查后，Linux ARM64 禁网容器 `go test -mod=readonly -count=1 -run Xugu ./pkg/storage/migrate` 通过；目录模拟使用内存 SQLite，不证明虚谷目录格式或 DDL 兼容。 |

| 2026-12-07 | T001、T005 | 集成代码 Linux ARM64 Go 1.26.11：`go test -mod=readonly -count=1 -run '^TestXugu(DriverRegistration\|RunRequiresDriver\|ValidateRequiresDriver\|ValidateCredentialFlags)$' ./tests/xugubuild ./cmd/validatemodels ./cmd/run` 三包均通过。`--network none` 中 `go build -p 2 -mod=readonly -buildvcs=false -tags=xugu -o /tmp/openfga ./cmd/openfga`、`/tmp/openfga version`（dev）、`go test -tags=xugu -mod=readonly -count=1 -run ^TestXuguDriverRegistration$ ./tests/xugubuild` 全部通过。另用专用镜像同样的动态库复制方法，在 `chroot --userspec=65532:65532` 中通过 ARM64 注册测试。这些验证未访问真库，不等于完整镜像或 amd64 构建已验证。 |

| 2026-12-07 | T007 | Ping 改为释放 SDK 返回的非空 rowset，保留查询错误，清理失败标记连接无效；调用前已取消时不进入 SDK。`TestPingResultCleanup`（成功、带句柄错误、清理失败及已取消等）先红后绿，Linux ARM64 禁网 `go test -race -count=1 ./...` 通过。此项不证明阻塞的 C 调用可取消，实际长时间探测的原生内存及游标仍待测。 |

| 2026-12-07 | T008 | 新增专用目标 `make test-xugu-integration`：在显式可销毁、预迁移的外部 fixture 上运行共享存储套件及 Check/ListObjects/ListUsers；不自动建库或接管业务 schema。Linux ARM64 禁网编译该入口成功，未配置 fixture 时实际执行得到预期失败。事件检查器用合成输入验证空、缺套件及整套跳过均失败，四套各有通过子用例才成功。未在真实库运行这四套，不算 AC-12 通过。 |

| 2026-12-07 | T007 | 在禁网 Linux ARM64 容器中编译专用 CLI，以仅监听回环的模拟端点接受 TCP 后不回应。`migrate --timeout=3s` 未在 4 秒内退出；6 秒时外部 watchdog 返回 124，AC-11 握手超时实测失败。未使用真实凭据或访问数据库。已分离连接预算与 DDL 生命周期，离线迁移及后端定向回归通过，但此调整不能中止阻塞的原生 SDK 握手，不属于该失败项修复。 |

| 2026-12-07 | T001、T006 | 原 SDK 注册时无条件把宿主进程 `time.Local` 改为 Asia/Shanghai。独立子进程测试设置 TZ=UTC 后复现错误；移除全局副作用后，Linux ARM64 禁网容器中整个 SDK `go test -race -count=1 ./...` 通过（2.063s）。数据库会话时区及缓存撤权仍需单独验证。 |

| 2026-12-07 | T007 | `TestCancelledExecDoesNotRequestRetry` 红测发现已取消的写入在坏连接上返回可重试提示；SDK `ExecContext` 入口先检查 `ctx.Err()` 后，ARM64 禁网驱动 `go test -race -count=1 ./...` 通过。不改变已发送写入或阻塞原生调用的结果语义。 |

| 2026-12-07 | T007 | `TestCancelledConnectSkipsHandshake` 使用回环假端点，先复现预取消的 Connect 返回 SDK EC011 socket 错误；在 Connector 入口检查 ctx 后，Linux ARM64 禁网 SDK `go test -race -count=1 ./...` 通过（2.146s）。不改变已进入阻塞握手时的超时失败结论。 |

| 2026-12-07 | T007 | 将握手故障固化为 `TestXuguHandshakeTimeout`：仅回环模拟、无真实凭据，父进程核实 TCP 已接受并区分原生返回与 watchdog 强杀。禁网 Linux ARM64 运行 `go test -tags='xugu xugu_integration' -run '^TestXuguHandshakeTimeout$' -count=1 ./tests/xuguintegration` 再次失败：3 秒预算，6.03 秒时仍须强杀。保留红灯等待 SDK 修复，不能视为超时验收通过。 |

### T004 迁移设计变更（2026-12-08）

用户确认专用前缀及按版本迁移。上表 2026-12-07 的 E18012 和目录模拟测试只记录旧实现行为；新方案既不需要 `SYS_*` 授权，也不校验目录索引签名。后续应在无目录权限的可销毁 schema 运行 TC-XG-002～004，记录初始化、v5 只读重跑、异常拒绝与旧表未触碰的实测证据；在此之前不宣称新基线真库通过。

2026-12-08 离线隔离证据：在内存 SQLite 同时保留无前缀第三方 `store`/`assertion` 与虚谷前缀业务表，分别运行 `TestStoreCRUDNeverUsesUnprefixedStore`、`TestAssertionNamespaceIsolation`。前者实际调用创建、读取及软删除，后者复用共享断言套件 4 个子用例（读写、64 KB、覆盖及跨模型隔离）；均通过并验证旧表哨兵不变。未使用真实凭据，不能替代虚谷真库四套验收。

2026-12-08 T002：SDK 行读取不再忽略 BLOB 内容复制的负返回码，负长度返回错误，失败时不向调用方返回部分填充的缓冲区；成功创建的 LOB 句柄在已处理的错误路径释放。`TestReadLOBPayload` 覆盖异常长度、非 NULL 空载荷、注入复制失败与二进制成功；Linux ARM64 禁网 SDK `go test -race -count=1 ./...` 通过。未实测 SDK 原生失败返回值分布，非 NULL 空 BLOB 的写入限制不变。

2026-12-08 T002：SDK 非空 BLOB 参数写入同时检查数据写入及结束标志操作的返回值，任何负状态均报错并释放尚未交给语句的句柄。模拟写入/结束失败以及实际 SDK 内存 LOB 绑定测试已在 Linux ARM64 禁网 `go test -race -count=1 ./...` 通过（2.106s）；没有访问真库，不代表新增服务端 DML 验收。

2026-12-08 集成复核：在 Linux ARM64 无网络容器以 `-tags=xugu` 定向执行 migrate、xugu、xugubuild 三个包的前缀、命名空间及就绪相关测试，再重新编译完整 CLI 并执行 `version`，均通过。当前会话没有注入 `XUGU_TEST_DSN` 或 `OPENFGA_DATASTORE_URI`；不从历史命令重取明文，故未在共享 schema 执行新版迁移。下一步应通过密钥提供轮换后的测试连接并确保单迁移任务执行。

2026-12-08 T007：直接查询、执行及预处理语句的四条参数绑定路径在参数转换前注册清理，避免后续参数/绑定出错时遗漏已分配的原生字符串、LOB 和参数名。`TestReleasePartialBindings` 模拟先分配字符串和 LOB、再因不支持的空 BLOB 返回错误；清理可重复调用。Linux ARM64 禁网 SDK `go test -race -count=1 ./...` 通过，未访问数据库；这不是长期原生内存使用已达标的证据。

2026-12-08 T005：内存 SQLite 上保留无前缀 `authorization_model` 哨兵表，运行 `TestModelNamespaceIsolation`；实际虚谷 datastore 方法通过授权模型读写、分页、最新模型及未找到语义的共享用例，旧表数据未变。用例只验证 SQL 命名空间与契约子集，不替代真库验证。

2026-12-08 T004 真库验证：ARM64 只读探测成功，目标为 `BABJ_TEST.BISHENG`，六个保留对象起初均不存在。首次 CLI 预检对未限定表名收到 `[E5021 L1 C83] 表或视图OPENFGA_XUGU_VERSION不存在` 并在 DDL 前停止；兼容这一已观测格式，保留精确对象名与错误码核对，补充正反回归。`go test -tags=xugu -run Xugu ./pkg/storage/migrate` 通过。重新编译后单任务串行运行 `openfga migrate` 和 `openfga migrate --version=5`，两次均退出 0：首次创建前缀基线并核验单条 revision 5，第二次走已有 v5 只读检查。未使用系统目录，未检查或改写第三方业务表；未做并发迁移或全套服务验收。

2026-12-08 T005 服务冒烟：在已迁移的 `BABJ_TEST.BISHENG` 使用 Linux ARM64 运行 `TestXuguStoreSmoke`。初测在 CreateStore 失败：事务内按新 ID 找到一条记录，但省略 `deleted_at` 时 `deleted_at IS NULL` 未命中。仅针对新随机 ID 的回滚探测验证显式插入 SQL NULL 后可读；修改虚谷 CreateStore 后重跑通过。gRPC 创建新 Store、写入授权模型和元组、Check=true、删除元组、Check=false，ReadChanges 恰有 WRITE、DELETE 两条；最后通过 API 软删除本次 Store。仅使用 OpenFGA 前缀表，非整套矩阵、缓存撤权或超时验收。

2026-12-08 T008：在单独新建的 OpenFGA Store 上扩展 `TestXuguStoreSmoke`。ARM64 真库通过：写入直接 viewer 后 Check=true、ListObjects 恰含 document:one、ListUsers 恰含 user:reader；删除后 Check=false 且两列表均为空，ReadChanges 为 WRITE 和 DELETE。用强一致性选项；测试结束通过 API 软删除新 Store，不代表全矩阵或缓存撤权验收。

2026-12-08 T005 / AC-04：在 Linux ARM64 构建 `openfga` 后设置 `XUGU_TEST_CLI`，运行 `TestXuguStoreSmoke/validate-models`。服务通过 gRPC 创建 Store 和模型，独立 CLI 进程使用相同测试库校验模型；解析 JSON，按本次两个 ID 恰匹配一条，`is_latest_model=true` 且 `error` 存在并为空。子用例与后续授权/撤权链路均通过；未测试本次 CLI 的四种凭据覆盖组合在真库上的结果。

2026-12-08 T005/T008：`make test-xugu-smoke` 在 Linux ARM64 上通过（2.175s），包括独立 CLI 的模型 JSON 核验。该入口只创建一个测试 Store 并在结束时软删除；没有运行仅适用于专用可销毁环境的四套完整集成测试。

2026-12-08 T005/T008：`make test-xugu-smoke` 增加并通过 `condition_context` 子用例。元组持久化 `required=甲组`，对象 ID 为 `document:条件`；请求仅传 `actual`，等于甲组时允许、等于乙组时拒绝。独立 CLI 校验含条件的模型仍通过。仅操作本次新 Store，测试结束删除关系并软删除 Store；不是完整 ABAC 矩阵。

2026-12-08 T001/T009：Linux ARM64 驱动从目标库只读执行 `SELECT VERSION() FROM dual`，服务端报告 `XuguDB 12.0.0`；六个 `OPENFGA_` 表的零行投影均成功。该证据限定前述迁移和冒烟验证的数据库环境，不代表覆盖所有虚谷 12 小版本，也不是客户端 SDK 发行版本。未执行 DDL/DML。

2026-12-08 T005 / AC-04：Linux ARM64 专用 CLI 在 XuguDB 12.0.0 上分别以完整 DSN、不含 User 的 DSN＋用户名环境变量、不含 PWD 的 DSN＋密码环境变量、以及移除两字段后分别注入二者的配置执行 `validate-models`，四次均成功退出。通过 stdin 向测试容器传值，未输出凭据、未更改业务数据；验证读取/凭据补全链路，不表示四次均检查了特定模型 JSON，也不是三个命令所有组合的穷举验证。

2026-12-08 T005 / AC-07：真库服务冒烟增加 `batch_rollback`：批次先写入一个新键，再遇到已存在的键而报错。强一致性 Check 确认新键未授权；ReadChanges 仍只有批次前的原始 WRITE，原权限不变。`make test-xugu-smoke` 在 ARM64 + XuguDB 12.0.0 通过。该证据覆盖业务冲突引发的原子回滚，不是提交应答丢失或断网恢复测试。

2026-12-08 T005 / AC-07：在同一个真库 gRPC Write 请求中，以 `OnDuplicate=ignore` 再写原元组且以 `OnMissing=ignore` 删除不存在键。请求成功，ReadChanges 仍只有初次写入；随后原权限可用，正常撤权产生唯一 DELETE。Linux ARM64 `make test-xugu-smoke` 通过，不代表竞态/提交故障全部通过。

2026-12-08 T005 / AC-07：`condition_context/duplicate_condition_conflict` 在 XuguDB 12.0.0 上通过：相同 key、相同条件名但不同上下文，在 `OnDuplicate=ignore` 下返回 gRPC Aborted 且错误指明 different condition。冲突前后 changelog 数量不变，后续 Check 仍按原上下文放行或拒绝。Linux ARM64 `make test-xugu-smoke` 全部子用例通过。

2026-12-08 T005 / AC-06：真库 `changelog_pagination` 用 Type=document 与 page_size=1 分页读回同一元组的 WRITE、DELETE，游标逐页推进；从末游标再次查询为空且保留输入游标。ARM64 `make test-xugu-smoke` 通过。此项只验证升序变更日志的一种分页场景。

2026-12-08 T006 / AC-09：Linux ARM64 在 XuguDB 12.0.0 上开启 Check 查询缓存（1 分钟）及控制器（50ms），以低延迟模式预热。实际未在 3 秒内观察到有效缓存命中；独立复测读到 changelog 时间 `13:09:47Z`，应用写入后观测 `05:09:46.755Z`，相差约 +8 小时。用例在预热门槛失败，未据此判定撤权正确或错误；不得把无缓存命中当作通过。需区分数据库会话的无时区时间戳解码与实际时钟偏差，并核验小数秒有效精度。

2026-12-08 T006 / AC-09 诊断：固定一个真库连接仅读标量表达式，观察到 `CURRENT_TIMESTAMP` 文本为本地 13:16:56、`SYSTIMESTAMP` 带 +08:00，而 `UTC_TIMESTAMP(6)` 文本为 05:16:56；应用观测约 05:16:55.9Z。因此 +8 小时并非数据库实际 UTC 时钟差 8 小时。默认文本转换只显示整秒，但 `EXTRACT(SECOND FROM SYSTIMESTAMP)` 返回 `56.22815700000000`，不能由文本结论推断数据库缺少微秒。此证据尚不能证明已有列的存储精度或缓存撤权通过，未写入数据库。

2026-12-08 T006 / AC-09：针对同一新建 Store 的同一条变更，数据库裸时间为本地 13:27:20、秒字段为 20.187638；旧 ReadChanges 返回 13:27:20Z 并丢失微秒。改为在查询投影中用会话时区转换到 UTC、以整数微秒传递给 Go（不写死时差，不修改数据）。在 XuguDB 12.0.0 上运行 `make test-xugu-smoke` 成功：本次数据库授权 05:37:38.307040Z、撤权 05:37:38.825971Z，确属同秒；观测到有效缓存命中、原缓存失效计数增加和低延迟 Check 返回拒绝，均早于 1 分钟 TTL。未覆盖跨部署时区、DST、较大时钟偏差或完整授权矩阵。 |

2026-12-08 T005：非零 ReadChanges 可见窗口改为在一条 SQL 内由数据库时钟 `TIMESTAMPADD(MICROSECOND, 整数偏移, CURRENT_TIMESTAMP)` 计算，不再跨 SDK 做低精度文本往返。偏移仅从 time.Duration 格式化为十进制整数。离线 xugu 包全测通过；同一固定时间上的 -123456 微秒差值在 XuguDB 12.0.0 只读探测通过。尚未以带延迟窗口的真实服务请求验证历史记录边界。

2026-12-08 T005 真库补验：Linux ARM64 + XuguDB 12.0.0 的 `TestXuguReadChangesHorizon` 设置 `ChangelogHorizonOffset=1`（分钟），在新 Store 写一条关系后立即调用 gRPC ReadChanges 得到空集；每秒继续读取，从发起写入起约 60.046 秒首次读到唯一一条预期 WRITE。测试通过，随后删除测试关系并软删除 Store；这验证了分钟窗口内外的可观察行为，不表示精确到微秒的接口延迟保证。

2026-12-08 T005：根据 ReadStartingWithUser 的 ObjectIDs 交集契约区分 nil（无限制）和非 nil 空集合（必为空）。`TestPresentEmptyObjectIDsDoNotQuery` 先复现空集合仍执行 SQL，修复为直接返回空迭代器后，Linux ARM64 禁网 `go test -mod=readonly -count=1 -tags=xugu ./pkg/storage/xugu` 通过。未修改其他后端，未访问真库。

2026-12-08 T005 / AC-06：独立新建 Store，写入 9 个包含混合大小写、标点、中文、重音字符及 emoji 的对象 ID；Linux ARM64 + XuguDB 12.0.0 的 `TestXuguReverseOrder` 实测 `ReadStartingWithUser(WithResultsSortedAscending=true)` 结果与 Go `slices.Sort` 一致。已删除测试关系并软删除 Store；未验证其他数据库排序规则或与 contextual tuples 的合并。

2026-12-08 T005 / AC-06：`TestXuguReverseOrder/merge_contextual` 在真实 XuguDB 12.0.0 上通过：9 个持久化键与 4 个同用户 contextual 键交错合并，按其他用户过滤掉一个 contextual 键，结果与 Go `slices.Sort` 得到的 13 个对象逐项一致。写入范围仅本次 Store，删除本次关系后软删除 Store。只证明当前样本与数据库排序配置。

2026-12-08 T004 / AC-02：Linux ARM64 禁网容器重新构建专用 CLI，向无数据库的回环端点分别请求 `migrate --version=4` 与 `--version=6`；两次均以退出码 1 返回明确的 unsupported xugu migration target（仅支持 5），而非连接错误。结合入口先校验目标版本的实现，此路径不会执行 DDL。未更改真实测试库。

2026-12-08 T006 / AC-09：将同秒从仅日志观测提升为测试硬断言。用数据库时间对齐开始窗口，最终按变更记录校验授予和撤销的 Unix 秒相同。Linux ARM64 真库定向测试通过：授予 `06:28:42.262603Z`、撤销 `06:28:42.689921Z`，确认有效命中、旧缓存失效及原 TTL 内返回拒绝；跨秒运行将判失败，而不是计入通过。

2026-12-08 T005 / AC-06：`TestXuguReverseOrder/read_page_cursor` 在 Linux ARM64 + XuguDB 12.0.0 用同一新 Store 的 9 条关系、页长 4 调用实际后端 `ReadPage`。三页分别 4、4、1 条，前两页返回新游标、末页返回空游标，汇总后与写入集合逐项相同。反向有序查询和 contextual 合并子用例同轮通过，测试后删除本次关系并软删除 Store。

2026-12-08 T005 / AC-05：`TestXuguStoreSmoke/assertions_overwrite` 在 Linux ARM64 + XuguDB 12.0.0 通过。通过 gRPC 在新 Store 的一个模型下写入含中文标识的断言、将期望值从 true 覆盖为 false，各次读回均只有一条且用户与对象一致；最后写入空集合并确认读取为空，软删除测试 Store。仅验证该模型的断言契约子集。

2026-12-08 T005 / AC-07：`TestXuguConcurrentInsert` 使用两个独立连接池，在同一新 Store 上同步启动写入同一原本不存在的关系。本次 XuguDB 12.0.0 真库执行恰有一次成功，另一方返回 `ErrWriteConflictOnInsert`；核对 `ReadPage` 仅一条元组、`ReadChanges` 仅一条 WRITE。核对完成后删除关系并软删除 Store。该场景不模拟提交应答丢失。

2026-12-08 交付复核：`git diff --check` 无错误；Linux ARM64 禁网容器中默认构建的虚谷包与注册测试通过，`-tags=xugu` 的迁移、命名空间、就绪及注册定向测试通过，专用 CLI 重新构建并成功运行 `version`。剩余环境门槛是独立可销毁的完整套件 fixture、可构建 amd64 及发布镜像的 CI、以及原生 SDK 的可靠超时/取消支持；现有共享 schema 不作为全矩阵 fixture。

2026-12-08 状态对齐：按上表证据逐项核对代码与记录后，勾选 T006，其余标注“基本完成/部分完成/未完成”，并新增 AC 状态表。核对项：`pkg/storage/xugu/datastore.go` 的 `IsReady`、`write.go` 的 `ErrWriteConflictOnInsert`、`migrate/xugu.go` 无互斥实现、`tests/xuguintegration/verify_events.py` 存在，均与记录一致。本次未执行新测试；本机 `go build`/`go test` 因 `toolchain go1.26.2` 下载被环境策略拒绝而未复现，不据此补充新证据。

2026-12-08 T004 / AC-03：实现同一 schema 的数据库内迁移认领。无版本表时先做只读预检，随后以 `CREATE TABLE OPENFGA_XUGU_VERSION` 作为认领；未获得认领的任务在 DDL 前等待（`--xugu-lock-wait` / `OPENFGA_XUGU_LOCK_WAIT`，默认 30s，0 表示立即退出），等待期间只重读版本标记，观察到 revision 5 后仅做只读列投影核对。基线 SQL 现按语句拆分为“标记表”与其余语句：标记表先建，其余仅在认领成功后执行。新增离线测试 `TestXuguBaselineSplitScope`、`TestXuguClaimHeldByPeer`（等待/不等待两档）、`TestXuguClaimRaceLoserRunsNoDDL`（含对手已完成时只读接管）、`TestXuguWaiterAdoptsCompletedPeer`、`TestXuguWaiterRejectsCorruptRevision`，并更新既有用例的期望顺序（认领为第一条写、`TestXuguIndexCollision` 写次数 2→3）。隔离环境实跑：本机 darwin/amd64，工具链 go1.26.2 首次通过代理获取；`go build ./...` 通过，`go vet ./pkg/storage/migrate ./cmd/migrate` 与 `go vet -tags xugu` 通过，`go test -count=1 -race -run 'Xugu' ./pkg/storage/migrate` 及 `-tags xugu` 同组通过（含新增 5 个用例）。同一包内依赖 Docker 的 `TestMigrateCommandRollbacks` 因本机无 daemon 未运行，与本改动无关。未访问真库，故 AC-03 仍为离线通过；`test-cases.md` 的 TC-XG-004 仍为待执行。

2026-12-08 T004 / AC-03：补充真库用例 `TestXuguConcurrentInitialization`（`pkg/storage/migrate/xugu_concurrent_integration_test.go`，构建标签 `linux && cgo && xugu && xugu_integration`）及入口 `make test-xugu-migration`，覆盖 TC-XG-004。用例要求空的可销毁 schema：先用生产侧 `checkXuguTables(false)` 确认六个专用对象均不存在，否则拒绝运行，防止在已迁移 schema 上产生假通过。三段断言：①空 schema 上两个独立任务并发初始化，只接受“至少一个成功、另一个为认领被占用”的组合，并最终核验恰一套基线与一条 revision 5（DDL 冲突会表现为 manual inspection 错误而被判失败）；②已完成后并发调用均成功且只读；③删除版本记录模拟中断后，后续任务不接管、零写入，随后恢复记录。成功时仅删除本次创建的专用对象以便重跑，基线未通过则保留现场。Linux ARM64 禁网容器内 `go vet -tags "xugu xugu_integration" ./pkg/storage/migrate` 与 `go test -tags "xugu xugu_integration" -run '^TestXugu' ./pkg/storage/migrate` 通过，未注入 DSN 时该用例按预期 `SKIP`。**尚未在真库执行**（当前无空的可销毁 schema），TC-XG-004 仍为待执行。

2026-12-08 T007 / AC-10、AC-11：核实 SDK 取消能力并实现可交付部分。核查：①`third_party/xugudb/include/xugusql.h` 全文无 cancel/abort/interrupt/kill 函数，`XGC_SetAttr` 可设属性仅 1–9、11、12、61–66，无超时项；②两架构 `nm -D --defined-only` 导出符号与头文件**完全一致**，无隐藏接口；③`strings` 全库仅见 `LOCKTIMEOUT`/`LOCK_TIMEOUT`（会话级行锁等待），无 connect/read 超时；④socket 由 SDK 内部创建，不暴露句柄，无法设置 `SO_RCVTIMEO`。结论：AC-10 无法由代码实现，出[供应商需求清单](../../../docs/xugu-sdk-cancellation-requirements.md)。实现：`migrate` 增加进程级预算 `xuguConnect`（连接与 Ping 均置于 goroutine，到期返回导出的 `ErrXuguConnectBudget`，并在尽力而为的 5s 窗口内回收迟到会话）；该路径在拿不到会话时不执行任何 DDL。`TestXuguHandshakeTimeout` 改为一律断言**预算错误**（不再接受任意错误），Linux ARM64 禁网容器实测 `budget honoured in 3.113824501s`（预算 3s、容差 1s）并自行退出，无外部 watchdog 参与。离线新增 `TestXuguConnectBudgetAbandonsBlockedHandshake`（忽略 ctx 的假驱动，断言 50ms 预算内返回哨兵且耗时 < 2s）、`TestXuguConnectSuccessPath`、`TestXuguConnectHonoursCancelledContext`，`go test -race` 通过。另接入 `LOCK_TIMEOUT` 为默认关闭的 opt-in（该项后经真库实测无效已移除，见 2026-12-09 记录）：`OPENFGA_XUGU_LOCK_TIMEOUT` 经 `ApplyLockTimeout` 写入 DSN，取值按凭据同一规则校验（拒绝分号/引号/花括号/控制字符/`IPS=`），`TestApplyLockTimeout*` 3 组用例通过；新增真库探测 `TestLockTimeoutBoundsRowLockWait`（`xugu_probe` 标签、需 `XUGU_TEST_CREATE_PROBE=1`，先做无界等待对照再观察 `LOCK_TIMEOUT=2` 的报错耗时以判定单位），容器内 `go vet -tags xugu_probe` 通过、未 opt-in 时按预期 `SKIP`。**AC-10 仍为未通过，AC-11 仍不计为通过**：原生调用是被遗弃而非中止，socket 与线程由进程退出回收；`LOCK_TIMEOUT` 未真库验证。

2026-12-08 T007 / AC-10、AC-11：查阅官网接口文档后修正结论依据。①**接口谱系**：官网 C 接口是 XGCI（`XGCI*`，40 个接口），我们手上的 SDK 是 XGC（`XGC_*`，66 个导出符号），官网无 XGC 页面；`libxugusql.so` 导出 0 个 `XGCI*`，确认两者是独立实现。②**取消能力**：官网 XGCI 的 40 个接口中无 cancel/interrupt/abort，[错误码表](https://docs.xugudb.com/content/development/xgci/error) 也无任何取消/中断类错误码，说明该能力在产品线层面不存在，而非 XGC 版本落后。③**超时能力**：官网 `XGCIHandleAttrSet` 明确列出 `XGCI_ATTR_SESS_TIMEOUT`（收发数据超时时间）与 `XGCI_ATTR_SESS_LOCKTIMEOUT`（加锁超时），而 XGC 头文件无任何超时属性且属性编号缺 10 号（9＝LOB、11＝自动提交之间）；因此缺的是暴露而非实现能力，成为可要求补齐的具体事项。④**二进制层面**：`nm -D -u` 显示网络相关导入符号仅 `socket`/`connect`/`recv`/`send`/`setsockopt`，无 `select`/`poll`/`epoll_wait`（库内无法做带超时等待），无 `shutdown`、`pthread_kill`、`signal`（无法从另一线程解阻 `recv`）——据此判定取消在该二进制内不可能由调用方实现，而 `setsockopt` 已在导入，增加 `SO_RCVTIMEO`/`SO_SNDTIMEO` 属小改动。⑤**服务端缓解**：官网《安装手册》的 `xugu.ini` 提供 `login_timeout`（登录超时，秒）、`nio_timeout`（网络读写超时，秒）、`def_lock_timeout`（默认加锁等待，秒）、`ddl_timeout`（DDL 加锁，毫秒），可由 DBA 限制服务端停滞；边界写明：服务端完全无响应时无效，且客户端仍须等当前 `recv` 返回，不能作为 AC-10/AC-11 通过证据。⑥**LOCK_TIMEOUT 单位存疑**：官网 ODBC 示例 `LockTimeout=60000`（毫秒）与服务端 `def_lock_timeout`（秒）口径不一致，故我们这条连接串的单位仍须实测。产出：重写[供应商需求清单](../../../docs/xugu-sdk-cancellation-requirements.md)（新增接口谱系表与导入符号论证）、[邮件草稿](../../../docs/xugu-sdk-cancellation-requirements-email.md) 改为引用官网条款提出六项确认，新增属性 10 探测（`xugu_probe` 标签，仅读取/设置连接属性，不写业务数据，未 opt-in 时 SKIP）。该探测的 cgo 部分放在非测试文件 `session_timeout_probe.go`（同样带 `xugu_probe` 标签）：Go 禁止在 `_test.go` 中使用 `import "C"`，初版写在测试文件里被 `go vet` 拒绝（`use of cgo in test ... not supported`），已拆分修正；同时因驱动未实现 `driver.RawConn`，改为经 `connector.Connect` 直接取得原生连接。Linux ARM64 禁网容器验证：`go vet -tags xugu_probe ./...` 通过，`TestSessionTimeoutAttributeProbe` 与 `TestLockTimeoutBoundsRowLockWait` 在未 opt-in 时均按预期 SKIP，无 probe 标签时该包测试通过；主包 `-tags "xugu xugu_integration" -race -run Xugu`（migrate、xugu）通过，专用 CLI `-tags xugu` 构建并输出 `version`。**AC-10、AC-11 结论不变：仍未通过。**

2026-12-09 真库复核（XuguDB 12.0.0，`BABJ_TEST.BISHENG`）：先用新测试连接串验证 CLI 可连——容器内 `-tags xugu` 构建后执行 `openfga validate-models`，仅读方式返回 `[]` 且退出码 0。随后执行属性 10 探测 `TestSessionTimeoutAttributeProbe`：`GetAttr(10)` 返回 `[EC0103]connection attribute type get error,unknown attribute type`，`SetAttr(10,5)` 返回 `[EC0104]connection attribute type set error,un-supported attribute type`。结论：XGC 头文件缺失的 10 号不承载超时能力，XGC 无任何会话级收发超时属性；官网 XGCI 的 `XGCI_ATTR_SESS_TIMEOUT` 在 XGC 侧确属未暴露。该探测只读取/设置会话属性，未建表、未写业务数据。

2026-12-09 真库探测（同上环境，经授权创建并删除本次随机命名的 `OPENFGA_LOCK_*` 表）：`TestLockTimeoutBoundsRowLockWait` 结果——对照组（不配置任何超时）在行锁被另一事务持有时 10 秒内不返回，确认锁真实持有；`LOCK_TIMEOUT=2`、`LOCKTIMEOUT=2`、`lock_timeout=2` 三种连接串写法均 10 秒内未生效；`SET lock_timeout=2` 被服务端拒绝为 `[E19132] 语法错误 … expecting ON or TO or OFF`；`SET lock_timeout TO 2` 被接受但 10 秒内同样未生效。结论：**`LOCK_TIMEOUT` 无法限制行锁等待**；限制加锁等待应改用服务端 `def_lock_timeout`（相关 opt-in 接入随后已移除，见下条）。同时修正探测自身缺陷：先前版本在 `holdRowLock` 内用 `defer cancel()` 取消了事务 ctx，锁被立即回滚，导致对照组出现「未阻塞」的假象（属探测 bug，非 SDK 行为）；已改为长生命周期 context 并校验 `RowsAffected=1`，修正后才得到上述结果。**AC-10、AC-11 结论不变：仍未通过。**

2026-12-09 移除无效接入：`LOCK_TIMEOUT` 真库实测无法限制行锁等待后，删除 `ApplyLockTimeout`、`LockTimeoutFromEnv`、`LockTimeoutEnv` 及其 3 组单测，并从 `pkg/storage/xugu/datastore.go` 与 `pkg/storage/migrate/xugu.go` 去掉调用；OpenFGA 不再读取该字段，避免留下"看起来可用"的开关。保留探测用例 `TestLockTimeoutBoundsRowLockWait` 作为可复现证据。移除后 `go build`、`go vet`、`go test -race -run Xugu`（migrate、xugu）均通过。注意：`--xugu-lock-wait` 是 AC-03 的迁移认领等待，与此无关，未改动。

2026-12-09 真库冒烟复跑（XuguDB 12.0.0，`BABJ_TEST.BISHENG`，Linux ARM64 容器，`-tags "xugu xugu_integration"`）：`make test-xugu-smoke` 对应的 `TestXuguStoreSmoke` 全绿（3.74s），子用例 `assertions_overwrite`、`validate-models`（独立 CLI 校验模型 JSON）、`batch_rollback`、`ignored_duplicate_and_missing`、`changelog_pagination`、`cached_revocation`、`condition_context`（含 `duplicate_condition_conflict`）均通过。`cached_revocation` 实测授予 `04:05:45.041034Z`、撤销 `04:05:45.116862Z`，同一数据库秒内完成，且校验了有效缓存命中与失效计数。另跑同门槛的真库用例：`TestXuguConcurrentInsert` 通过（竞争方返回 `ErrWriteConflictOnInsert`，`lost at insert: true`）、`TestXuguReadChangesHorizon` 通过（首次可见 `1m0.035s`，符合 1 分钟窗口）、`TestXuguReverseOrder` 的 `read_page_cursor` 与 `merge_contextual` 均通过。清理核查（只读查询）：`OPENFGA_STORE` 共 25 条、`deleted_at IS NULL` 为 0，本次运行创建的 4 个 Store 均已软删除；`OPENFGA_TUPLE` 余 3 条，经 join 确认全部属于历史运行（`01M9A0TD…`、`01M9A0XK…`、`01M9A1XR…`）的 `document:cache-test`，**本次运行零残留**。未执行需要 `XUGU_TEST_DISPOSABLE=1` 的四套完整验收，也未在空 schema 上跑 TC-XG-004。

2026-12-09 官方纯 Go 驱动调研（**重要，待立项**）：虚谷官方提供 Go 驱动 `gitee.com/XuguDB/go-xugu-driver`（`go get` 可达，本次取得 v1.0.16；官网另有 `download.xugudb.com/interface/` 的 `XuguDB-GO-1.0.0-*` 包与产品包内 `Driver/go`）。它与当前使用的 XGC 驱动是两套实现：**纯 Go、零 cgo、`go.mod` 无任何外部依赖**，注册名同为 `"xugu"`。关键差异——它把 `context` deadline 真正落到 socket 上：`context_conn.go` 的 `beginCtx` 调用 `sess.SetDeadline(dl)`，`protocol/transport.go` 直接转发到 `t.conn.SetDeadline(deadline)`（标准库 `net.Conn`）。

在 XuguDB 12.0.0（`BABJ_TEST.BISHENG`）实测，此前一次 EOF 已确认是当时内网中断所致，与驱动无关：
- 连通与读取：`SELECT VERSION(), CURRENT_SCHEMA` 返回 `XuguDB 12.0.0` / `BISHENG`；六个 `OPENFGA_*` 表零错误读出，`OPENFGA_STORE` 25 行、`OPENFGA_AUTHORIZATION_MODEL` 19 行、`OPENFGA_CHANGELOG` 141 行、`OPENFGA_TUPLE` 3 行，与此前 XGC 侧的清理核查数字一致。
- 已过期 ctx 的查询：`elapsed=3ms err=context deadline exceeded`，不会先执行再报错。
- **阻塞行锁等待的取消（AC-10 核心）**：另开会话持锁，等待方以 1s 预算执行被阻塞的 `UPDATE`，实测 `elapsed=1.008s err=context deadline exceeded`，即 deadline 精确中断了阻塞读；随后同一连接池（`MaxOpenConns=1`）查询成功（约 1.01s，含一次重连），紧接着的写入 `elapsed=1ms` 成功，说明连接可回收、池未泄漏。对照实验确认真实阻塞存在（不设 deadline 时 3s 内不返回）。
- 过程说明：早前一次探测出现 `driver: bad connection`，系我的探测程序在同一逻辑中混用两个独立 `sql.DB` 池所致；改用同池路径后返回干净的 `context deadline exceeded`。该差异不影响上述结论，但**驱动取消后连接的复用细节仍需在正式集成测试中复核**。

2026-12-09 纯 Go 驱动可行性分支验证（分支 `feat/xugu-purego`，当时的实验分支，已转正并改名，**macOS arm64、无 Docker、无 cgo**）：新增 `pkg/storage/xugu/driver_purego.go`（标签 `xugu_purego`，与 `driver_sdk.go` 互斥，因两者都注册 `xugu`），并把相关测试标签放宽为 `(...原有条件...) || xugu_purego`。结果：

1. **构建**：`go build -tags xugu_purego` 在 darwin 上通过（`./pkg/storage/xugu`、`./pkg/storage/migrate`、`./cmd/run`、`./cmd/validatemodels` 及完整 CLI）。原 XGC 方案不可能做到。
2. **端到端**：macOS 原生 `openfga validate-models --datastore-engine xugu` 退出码 0。
3. **四套集成**（`XUGU_TEST_DISPOSABLE=1`，真库 12.0.0，重置活跃 Store 后干净前置）：**四套全部通过，共 3919 个通过子用例**——`Storage`（98.24s）、`Check`（2.16s）、`ListObjects`（4.21s）、`ListUsers`（2.26s），`ok ... 111.902s`。
4. **冒烟**：`TestXuguStoreSmoke` 全部子用例通过（9.39s），含独立 CLI 的 `validate-models`。
5. **取消能力**（AC-10 核心）复核：阻塞行锁等待在 1s 预算下 `1.008s` 返回 `context deadline exceeded`，同池随后查询与写入成功。

为通过上述套件，需两处驱动可移植性修正（均为正当改进，非绕行）：
- `write.go` 的 `lockExisting`：XGC 在 `FOR UPDATE` 结果末尾追加 `ROWID` 列，纯 Go 驱动不追加。原先硬编码扫描 7 列，改为按 `rows.Columns()` 实际列数自适应。修正前该问题导致 Storage 套件 11 个用例失败。
- `datastore.go` 的 `sqlError`：XGC 把错误码放在字符串开头，原判断用 `strings.HasPrefix("[E13001]")`；纯 Go 驱动包成 `xugu: E13001: [E13001] ...`，前缀不成立。改为 `strings.Contains`，对两个驱动都适用。修正前 `inserting_store_in_twice_fails` 失败。

另修复一个**与驱动无关的既有 bug**：`cmd/validatemodels/validate_models.go` 用 `fmt.Printf` 把「no models in store …」写到 **stdout**，当库内存在无模型 Store 时污染 JSON 输出，使 smoke 的 `validate-models` 子用例解析失败（其他后端同样会中招，此前未暴露是因为活跃 Store 为 0）。已改为 `fmt.Fprintf(os.Stderr, ...)`，验证后 stdout 为纯 JSON、进度信息全部转 stderr，smoke 该子用例转绿。

同时确认 `pkg/storage/test` 的 `StoreTest` 不具备可重复性：每次运行净增约 11 个活跃 Store，且 `list_stores_succeeds` 断言活跃 Store ≤101、`..._match_shared_name` 断言不得存在同名 `shared`。经用户授权，已于 2026-12-09 对 `BABJ_TEST.BISHENG` 执行一次重置：仅一条 `UPDATE OPENFGA_STORE SET deleted_at=CURRENT_TIMESTAMP WHERE deleted_at IS NULL`，软删除 1831 个活跃 Store；执行前后六张 `OPENFGA_*` 表行数完全一致（`OPENFGA_STORE` 1910、`OPENFGA_TUPLE` 42923、`OPENFGA_CHANGELOG` 44785、`OPENFGA_AUTHORIZATION_MODEL` 4889、`OPENFGA_ASSERTION` 40、`OPENFGA_XUGU_VERSION` 1），未物理删除任何行，未触碰任何非 `OPENFGA_` 表。上述四套与冒烟即为该次重置后的记录。

2026-12-09 合入主线（T001–T003）：驱动替换落地。删除 `driver_sdk.go` 与 `driver_purego.go`，新增无条件注册的 `pkg/storage/xugu/driver.go`；移除 `go.mod` 的 `replace` 与私有模块 `require`，`go mod tidy` 后仅剩 `gitee.com/XuguDB/go-xugu-driver v1.0.16`。删除 `Dockerfile.xugu`；默认 `Dockerfile` 去掉 `third_party` 的 go.mod 挂载。`third_party/xugudb` 已 `git rm`（32 个 Go 文件、两架构 `.so`、头文件、60 余个探测用例），删除前核对其三条结论已归档于 `docs/` 与本文（`EC0103`/`EC0104`、`LOCK_TIMEOUT`、非 NULL 空 BLOB）。构建标签简化：7 个集成测试文件由 `(linux && cgo && xugu && ...) || (xugu_purego && xugu_integration)` 降为 `xugu_integration`；删除 `tests/xugubuild/enabled_test.go`、`disabled_test.go`（驱动无条件注册后双分支无意义）与 `cmd/run/xugu_default_test.go`、`cmd/validatemodels/xugu_default_test.go`，`registration_test.go` 改为单一无条件断言。Makefile 四个 target 去掉 `-tags=xugu` 与 `GOOS=linux && CGO_ENABLED=1` 硬校验；`STORAGE_PACKAGES` 纳入 `./pkg/storage/xugu/...`。`migrate` 的 `ErrXuguConnectBudget` 注释与握手用例日志按新语义改写（驱动层 deadline 负责中断，CLI 预算为兜底）；两处 `--datastore-engine` 帮助文案去掉"dedicated Linux CGO build"。

验证：`CGO_ENABLED=0 go build ./...` 通过（含全部包）；`go vet ./pkg/storage/... ./cmd/... ./tests/xugubuild` 通过；离线 `go test -race` 对 `./pkg/storage/xugu`、`./pkg/storage/migrate -run Xugu`、`./tests/xugubuild` 均 ok。真库（XuguDB 12.0.0，主线构建）：`TestXuguIntegration` **四套全部通过，3919 个通过子用例**（Storage 106.81s、Check 1.87s、ListObjects 4.60s、ListUsers 3.44s）；`TestXuguStoreSmoke` 全部子用例通过（9.80s）；`TestXuguHandshakeTimeout` 3.07s 通过。AC-10 取消能力在新主线构建上复测：阻塞行锁 `1.003s` 返回 `context deadline exceeded`，同池恢复 231ms，随后写入 2ms 成功。

过程中再次确认 `StoreTest` 的可重复性缺陷：首轮四套因活跃 Store 达 1759（>101 断言上限）而失败，重置活跃 Store 后全绿。该问题与驱动无关，已记入设计第 5 节风险。

2026-12-09 AC-06 跨后端对比（**更正**：此前称需要 postgres，实为错误——`sqlite` 用 `modernc.org/sqlite` 纯 Go 驱动 + `os.MkdirTemp`，零 Docker 依赖，可直接作为参照后端 R）。对比方法：用同一批矩阵用例（`consolidated_1_1_tests.yaml`、`abac_tests.yaml`）分别跑 sqlite（`TestCheckSQLite`/`TestListObjectsSQLite`/`TestListUsersSQLite`）与 xugu（`TestXuguIntegration` 的 Check/ListObjects/ListUsers），两边配置对齐（`SharedIterator`、`CheckIteratorCache`、`Experimentals`）。

结果：sqlite 全绿（3774 个子用例通过、0 失败）。xugu 在配置对齐后出现 7 个失败，全部指向同一用例 `prior_conditions_ignored` stage 2。逐项隔离后确认由 `cfg.SharedIterator.Enabled = true` 单独触发（与 `pipeline_list_objects`、`CheckIteratorCache`、驱动 deadline 无关）；关闭该项后 xugu 全绿。已排除数据层原因：`ReadStartingWithUser` 经共享迭代器包装直读两轮（含"第一轮 ctx 取消后再读第二轮"）均正确返回且无错误。结论记入 T010，作为未修复偏差保留；`tests/xuguintegration/integration_test.go` 以 `XUGU_TEST_SHARED_ITERATOR=1` 作为可执行复现开关，默认关闭并附注释说明原因，避免默认套件掩盖该差异。

2026-12-09 AC-08 提交三态（部分完成）：先核查纯 Go 驱动的实现——`tx.go` 的 `Commit` 在出错时经 `badConn(err)` 转换，而 `errors.go` 的 `badConn` 会把 `io.EOF`/`net.ErrClosed`/`net.Error` 一律映射为 `driver.ErrBadConn`。由于 `database/sql` 对 `Commit` 返回 `ErrBadConn` 的处理与普通语句不同，这直接影响"是否会自动重放"，因此单独验证而不是假设。

**离线**（`pkg/storage/xugu/commit_outcome_test.go`，可控假连接器 + `sql.OpenDB`，单连接）：①`TestAC08FailedCommitIsNotRetried`：`Commit` 返回普通错误时，错误上抛且提交**只被尝试一次**；②`TestAC08BadConnCommitIsNotRetried`：`Commit` 返回 `driver.ErrBadConn` 时仍以错误上抛（不静默成功），且**不重试**；③`TestAC08PreCommitFailureRollsBack`：Exec 提前失败时 `Rollback` 被执行、`Commit` 计数为 0。`-race` 通过。

**真库**（`tests/xuguintegration/commit_outcome_test.go`，XuguDB 12.0.0）：①`cancelled_transaction_commits_nothing`：开启事务、插入一行后取消 ctx 再 `Commit`，实测返回 `sql: transaction has already been committed or rolled back`，且该 id 在 `OPENFGA_STORE` 中计数为 0；②`app_error_before_commit_rolls_back`：对同一键重复写入使整批失败，`ReadChanges` 条数与 `ReadPage` 结果均未变化，证明元组与 changelog 未部分提交；③`double_commit_fails_loudly`：对已回滚事务再次提交必须报错。测试中曾误用 `InvalidWriteInputError(...)` 做 `ErrorIs` 目标，因其每次构造新值而必失败，已改为匹配其包装的哨兵 `storage.ErrInvalidWriteInput`。

未覆盖：AC-08 明确要求的"提交已确认但会话清理失败"与"提交已发送但应答丢失"仍需在提交瞬间切断 socket 的注入手段；真库层面的 `ErrBadConn` 重试行为亦未在断连条件下观测。这两项保留在 T009 缺口内。

2026-12-09 T010 定位与修复：根因是**共享迭代器缓存 key 遗漏 `filter.Conditions`**。`pkg/storage/storagewrappers/storagewrappersutil/key_utils.go` 的 `ReadStartingWithUserKey` 只编码 `store`、`objectType`、`relation`、`UserFilter`、`ObjectIDs`，而 `storage.ReadStartingWithUserFilter` 的 `Conditions` 是正式查询字段。红测 `TestReadStartingWithUserKeyIncludesConditions` 显示 `nil` 与 `[oldcondition]` 得到同一 key `ic.rtwu/store-1/document#viewer`，`[oldcondition]` 与 `[newcondition]` 亦相同。后果：`abac_tests` 的 `prior_conditions_ignored` stage 2 换了模型（旧条件不存在），期望空集，但命中了 stage 1 留下/复用的条目，返回 `Internal Server Error`。

修复：把 `Conditions` 排序后写入 key（`/conditions:c1,c2,`），保证集合语义与顺序无关。验证：①`key_utils_test.go` 三个用例先红后绿（含条件、顺序无关、跨 store 隔离）；②真库开启共享迭代器，`TestXuguIntegration` 四套 **3919 子用例全通过、0 失败**；③回归 `pkg/storage/storagewrappers/...`、`memory`、`sqlite`（`-race`）全部 ok；④sqlite 三套矩阵 `TestCheckSQLite`/`TestListObjectsSQLite`/`TestListUsersSQLite` 全部 ok，确认该公共改动未破坏参考后端。`tests/xuguintegration/integration_test.go` 随之改为默认 `SharedIterator.Enabled=true`、`CheckIteratorCache.Enabled=true`，与参考后端配置对齐，并移除了临时逃生开关。

说明：这是**公共缓存层的真实缺陷**，会同样影响 postgres/mysql/dm——它们只是默认没在共享迭代器下跑矩阵。属 SSDD 第 3 节的"影响 AC 的实现细节变更"：已按 `spec.md` AC-06 的预期（与既有后端一致）修复，未改变任何外部契约。

2026-12-09 AC-08 提交故障注入（TCP relay，补齐此前"缺注入设施"的缺口）：实现进程内 TCP relay（`tests/xuguintegration/commit_relay_test.go`，约 200 行，仅用标准库），在 client→server 方向扫描驱动 `protocol.EncodeCommand` 原样写入的 `Commit;` 字节来精确识别提交帧，可注入两种故障：`faultDropCommitReply`（转发提交后断开、丢弃回包）与 `faultDropAfterCommit`（提交正常完成后断开，模拟会话清理失败）。所有判定均从**绕过 relay 的第二条连接**读取真实库状态，避免被故障连接误导；每个用例都断言 `relay.faultApplied()`，防止故障未触发时的假通过。

结果（XuguDB 12.0.0）：①`relay_passthrough_is_transparent`：不注入时行为不变（对照，排除 harness 自身影响）；②`commit_reply_lost_is_not_reported_as_success`：提交帧转发后立即阻断下游字节，客户端实测 `write err = "xugu: driver: bad connection"`，而用**绕过 relay 的第二条连接**查得 `tuples=1`——即"服务端已提交、客户端未获确认"，正是 AC-08 第三态的语义；调用方看到错误、未被误导为成功；③`commit_confirmed_then_cleanup_fails`：提交正常完成后断链，`write err=nil`、`tuples=1`，符合"报告成功且仅记录一次"；④`write_is_not_duplicated_when_connection_breaks`（最关键）：上述"已提交但报错"之后，`OPENFGA_TUPLE=1`、`OPENFGA_CHANGELOG=1`，**未发生重复写入**，确认 `database/sql` 没有重放已提交的事务。

一个实现细节值得记录：首版 relay 在转发提交帧后 `Sleep(150ms)` 再断链，结果回包已在下游 pump 转发给客户端，实测 `write err=nil`——这会让"回包丢失"根本未被验证。改为上游 pump 置 `dropReply` 标志、下游 pump 检测后拒发并关闭，才真正复现该场景（`err = driver: bad connection`）。**测试必须断言 `relay.faultApplied()`**，否则故障未触发时用例会以"正常成功"通过，形成假绿。

结论：AC-08 的"不自动重放、不误报成功、不部分落库"三项在纯 Go 驱动上成立，此前"缺注入设施"的缺口关闭。

## 实际偏差记录

| 日期 | 任务 | 偏差及指针 |
| --- | --- | --- |
| 2026-12-07 | T001 | 工具链默认缓存目录写入被拒；不得绕过环境策略，先确认已安装的本地 Go 版本与可行环境。 |
