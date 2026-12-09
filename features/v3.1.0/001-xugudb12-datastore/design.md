# 特性设计：F001 OpenFGA 支持虚谷 12

版本：v3.1.0；最后更新：2026-12-09；状态：**设计已确认（C，2026-12-07；2026-12-09 修订确认）**。驱动已从 XGC 私有 SDK 换为官方纯 Go 驱动（`gitee.com/XuguDB/go-xugu-driver` v1.0.16），构建随之简化、取消与超时改由 socket deadline 实现。已完成：T001–T008、T010（含一个公共缓存层缺陷修复）。未闭合：AC-08 的两种提交故障态（缺注入设施）、AC-12 的发布项（驱动 LICENSE 为发布门禁）、AC-06 的机械化逐条比对。逐项证据见[任务](tasks.md)，参考用例见 [test-cases.md](test-cases.md)。

## 1. 目标与非目标

实现 AC-01～12：虚谷 12 新库初始化、服务和校验命令、随普通构建分发，以及既有存储与授权行为的真库一致性。保留默认构建、现有后端和公开协议；不搬迁存量数据库、不单独更改 ListObjects 取消语义。本次修订额外明确：取消与超时由驱动的 socket deadline 实现，不再依赖进程级止损。

## 2. 架构约束检查

| 宪章 | 设计约束与验证 |
| --- | --- |
| [C1](../../../docs/constitution.md) | 驱动是传输层实现，不改判定逻辑。用同一模型与元组验证 Check、ListObjects、ListUsers 结果不因驱动替换而改变；同秒撤销缓存仍须在原 TTL 内拒绝。 |
| C2 | 不改 `OpenFGADatastore` 接口；各实现的可观察行为一致。执行共享存储契约与隔离、故障注入测试，驱动替换后重新取证。 |
| C3 | 不修改 protobuf 与对外协议；`xugu` 仍为显式引擎选择。分别校验存储错误、命令及 HTTP/gRPC 可观察结果。 |
| C4 | **本次核心收益**：纯 Go 驱动把 `context` deadline 落到 `net.Conn.SetDeadline`，阻塞读可被中断。验证首行前与后续行阻塞、写入与提交阶段，并观察连接回收。 |

真库证据：Linux ARM64 与 macOS arm64 上，针对 XuguDB 12.0.0，四套集成共 3919 个子用例通过，含 C1 的授权矩阵与 C2 的共享存储契约；C4 的阻塞行锁等待在 1s 预算下 1.008s 返回 `context deadline exceeded`，同池随后查询与写入成功。C3 的独立模型校验已通过。仍缺：跨后端同输入对比（归 T008）、故障注入（AC-08）、非 Linux 目标的真库链路。

## 3. 关键决策

**D1 使用官方纯 Go 驱动，随普通构建分发。** 唯一实现为 `gitee.com/XuguDB/go-xugu-driver`，以 Go 模块引入，不 vendor、不复制源码、不引入动态库。默认构建即内置 `xugu` 引擎，无 CGO、无专用构建标签、无独立镜像。理由：该驱动零外部依赖，可直接控制 socket，使 C4 可实现；而 XGC 私有 SDK 无法中断阻塞调用，已由头文件、导出符号与导入符号三重证实。

- XGC 接入整体移除：`pkg/storage/xugu/driver_sdk.go`、`Dockerfile.xugu`、`go.mod` 中的 `replace` 与 `require`、`third_party/xugudb`。
- `xugu` 标签与 `xugu_integration` 标签的含义变为"跑真库集成"，不再代表"启用驱动"。
- 风险：该模块当前无 LICENSE 文件（Q-01）。设计上以"只依赖 Go module、不 vendor、不复制源码"把合规面收敛到分发时的许可确认，并将其列为发布门禁；若许可无法确认，则不发布含该依赖的产物。

**D2 复用公共存储逻辑，按驱动差异适配。** 继续以 [sqlcommon](../../../pkg/storage/sqlcommon/sqlcommon.go) 与 [dm](../../../pkg/storage/dm/dm.go) 为参考，不改公共逻辑。已验证两处必须按驱动能力自适应，不得写死某一驱动的行为：

- `write.go` 的 `lockExisting`：XGC 在 `FOR UPDATE` 结果末尾追加 `ROWID` 列，纯 Go 驱动不追加。按 `rows.Columns()` 实际列数扫描，多余列吸收为丢弃变量。
- `datastore.go` 的 `sqlError`：两驱动包装错误的方式不同（前者前缀、后者嵌套）。按错误码子串匹配 `[E13001]`，而非前缀。

**D3 显式事务结果。** 决策不变：区分可确认回滚、已确认提交、提交结果未知；已确认提交后清理失败保留成功并淘汰连接；应答丢失不自动重放。纯 Go 驱动实现了 `driver.SessionResetter`（`ResetSession` 在事务未结束时回滚），与连接池契约一致，不再依赖 XGC 的失效标记。

**D4 按版本迁移，专用对象隔离。** 决策不变：仅虚谷使用六个 `OPENFGA_*` 对象名，无前缀旧表不接管，不查 `SYS_*`，v5 只读重跑。并发初始化沿用数据库内认领：以 `CREATE TABLE OPENFGA_XUGU_VERSION` 作为认领，等待方只重读版本标记。

驱动替换后，认领机制的前提需重新验证：纯 Go 驱动对同名 `CREATE TABLE` 冲突的服务端行为（立即报错还是阻塞）尚未实测，TC-XG-004 仍需在新驱动上执行。

**D5 取消与超时（本次新增）。** 原设计把取消列为"能力缺失、只做进程级止损"，该前提已被推翻，改为：

| 场景 | 实现 | 验收观察点 |
| --- | --- | --- |
| 读取在首行前/后续行阻塞 | `ExecContext`/`QueryContext` 的 deadline 经 `Session.SetDeadline` → `tcpTransport.SetDeadline` → `net.Conn.SetDeadline` | 阻塞语句在预算附近返回 `context deadline exceeded`，而非等到数据到达 |
| 迁移握手预算 | 同上，连接预算由 `--timeout` 控制 | 3s 预算、1s 容差内返回超时，且未执行 DDL |
| 超时后连接处置 | 驱动在超时后使该连接不可用，连接池重建 | 小连接池（`MaxOpenConns=1`）在取消后仍能服务新请求 |

`migrate` 原有的进程级预算（`ErrXuguConnectBudget`）保留为兜底：即使驱动层未生效，CLI 也不会越过预算执行 DDL。但其语义须改写为"兜底"，不再是唯一手段。

**D6 公共缓存逻辑原则上不改，但缓存 key 的完备性缺陷必须修。** 原决策是"不改公共缓存算法"，在 T010 之后需要精确化：算法本身（失效、共享、TTL）保持不动，但**缓存 key 必须完整覆盖影响结果集的查询字段**。实测发现 `ReadStartingWithUserKey` 遗漏了 `filter.Conditions`，导致条件不同的查询共用条目，`abac_tests` 的 `prior_conditions_ignored` 因此在 ListObjects 返回 500。该缺陷跨后端存在（postgres/mysql/dm 只是没在共享迭代器下跑矩阵），已按"补全 key"修复，未改算法。其余缓存假设仍以真实库验证：变更时间精度与同秒撤权不满足则不放行对应配置。

## 4. 现状与拟修改点

| 模块 | 已核实现状 | 已修改与结果 |
| --- | --- | --- |
| `pkg/storage/xugu/driver_sdk.go` | 仅在 `linux && cgo && xugu` 下注册 XGC 驱动。 | 已删除，改为无条件注册纯 Go 驱动（`driver.go`），不再需要构建标签。 |
| `pkg/storage/xugu/write.go` | `lockExisting` 硬编码扫描 7 列（含 XGC 的 ROWID）。 | 已改为按 `rows.Columns()` 实际列数自适应。 |
| `pkg/storage/xugu/datastore.go` | `sqlError` 用前缀匹配错误码；`New` 做 2s Ping。 | 已改为子串匹配；Ping 预算沿用。 |
| `pkg/storage/storagewrappers/storagewrappersutil/key_utils.go` | `ReadStartingWithUserKey` 未编码 `filter.Conditions`，条件不同的查询共用缓存条目。 | 已把排序后的条件集写入 key（T010）。公共改动，需回归所有后端。 |
| `Dockerfile.xugu` | 专用镜像：固定多架构索引、校验 `.so` 哈希、复制动态库、scratch 运行。 | 已删除。默认 [Dockerfile](../../../Dockerfile) 已去掉 `third_party` 的 go.mod 挂载。 |
| `go.mod` | `replace` 指向 `third_party/xugudb/...`，另有 `require`。 | 已删除 `replace` 与该 `require`；现仅依赖纯 Go 驱动模块。 |
| `third_party/xugudb` | 32 个 Go 文件、两架构 `.so`、头文件、60 余个探测用例。 | 已移除。其中「会话超时属性不存在」「LOCK_TIMEOUT 无效」两条结论已归档到 `tasks.md` 与需求清单，不随代码删除而丢失。 |
| 构建标签（10 个文件） | `linux && cgo && xugu && (amd64 \|\| arm64)` 等。 | 已降为只保留 `xugu_integration`；驱动不再需要标签门控。 |
| [assets](../../../assets/assets.go)、`assets/migrations/xugu/` | 基线随二进制嵌入。 | 不变。 |
| 测试入口（Makefile 4 个 target） | 均带 `-tags=xugu`；`test-xugu-smoke`/`test-xugu-migration` 还硬校验 `GOOS=linux && CGO_ENABLED=1`。 | 已去掉驱动标签与 Linux/CGO 校验，只保留 `xugu_integration` 作为真库门槛与防空跑校验。 |
| `STORAGE_PACKAGES` / `MATRIX_PACKAGES` | 未包含 `pkg/storage/xugu`；默认 `make test` 不覆盖虚谷包。 | 已把 `./pkg/storage/xugu/...` 加入 `STORAGE_PACKAGES`；真库套件仍由专用 target 承担。 |
| `cmd/validatemodels` | 进度信息写 stdout，污染 JSON 输出。 | 改写到 stderr（已修）。 |

请求链保持"API → 命令 → 授权解析 → 存储 → 响应"。不新增公开协议字段。DSN、驱动模块版本及目标虚谷小版本为部署依赖，凭据不进入日志或测试输出。

## 5. 关键风险与待验证项

- **许可（Q-01）**：驱动模块无 LICENSE。任何发布动作前必须取得书面确认；在此之前只能内部验证，不对外分发。这是发布门禁，不是设计缺陷。
- **取消后的连接语义（Q-02，已验）**：实测取消后返回 `context deadline exceeded`（不是 `driver: bad connection`），`MaxOpenConns=1` 同池随后 231ms 恢复、写入 2ms 成功。验收仍须同时看"错误类型"与"同池复用"两项；两个独立 pool 混用会误导观察（实验阶段踩过）。
- **协议版本（Q-03）**：驱动默认声明 301，在 12.0.0 上实测可用；不排除旧版本需降到 201。若后续接入新版本失败，优先排查该值，不做静默降级。
- **服务端加锁等待**：`LOCK_TIMEOUT` 字段实测无效（三种键名与 `SET lock_timeout TO 2` 均无法限制等待），限制加锁等待只能用服务端参数 `def_lock_timeout`。该结论不随驱动更换而改变。
- **测试可重复性（已加前置检查）**：`StoreTest` 每次净增约 11 个活跃 Store，并断言活跃 Store ≤101、不得有同名 `shared`。现由 `pkg/storage/test/store_preconditions.go` 在任何写入前记录基线，脏 fixture 精确 `SKIP`（不误报失败），干净 fixture 正常执行；读取失败仍 `Fatal`，避免把读错误当跳过。真库集成仍推荐在可重置 fixture 上执行。
- **驱动版本与数据库版本对应**：官方文档标注适用 v12.10.13，本次仅在 12.0.0 验证。其他小版本不作兼容承诺。
- **默认构建的镜像体积与攻击面**：驱动进入默认二进制后，所有既有部署都会带上虚谷协议代码，即使不使用 `xugu` 引擎。这是"随普通构建分发"的直接代价，替代方案（保留专用构建）已因取消能力不可用被排除。需在交付说明中写明，并在 `make build` 后确认其他后端的默认行为与二进制可比性未受影响。
- **缓存 key 完备性（T010，已修）**：`ReadStartingWithUserKey` 曾遗漏 `filter.Conditions`，使条件不同的查询共用共享迭代器条目，`abac_tests` 的 `prior_conditions_ignored` 在 ListObjects 返回 500。已把排序后的条件集写入 key。教训：新增影响结果集的查询字段时，缓存 key 必须同步，否则缺陷跨后端潜伏且只在开启该缓存时暴露——回归时须覆盖 `pkg/storage/storagewrappers/...` 与至少一个参考后端的矩阵。
- **默认构建的回归范围**：驱动进入默认二进制意味着所有后端共用同一份构建。任何 `pkg/storage` 下的公共改动（如 T010）都必须跑 memory/sqlite 或矩阵套件验证，不能只验虚谷。
- **驱动注册名唯一性**：纯 Go 驱动注册名同为 `xugu`，与其他后端无冲突（其余后端不通过 `sql.Register` 注册）。但若将来引入第二个虚谷驱动，`init()` 会 panic，须靠构建约束而不是运行时判断来避免。

## 6. 测试入口与验收映射

| 规格 | 测试及证据（部分已执行，逐项结果见[任务](tasks.md)） |
| --- | --- |
| AC-01 | 无 CGO、无 `xugu` 标签的普通构建；在 Linux amd64/arm64、macOS、Windows 交叉构建，并在可用的目标上运行 `version` 与只读查询。 |
| AC-02、03 | 空库初始化、重复迁移、异常版本与半建库；两个部署任务并发提交，记录结构、版本和 DDL 审计（`make test-xugu-migration`）。 |
| AC-04 | 迁移、服务、`validate-models` 独立进程；解析目标模型 JSON 并核对 ID、最新标志与空错误。 |
| AC-05～07 | [共享存储测试](../../../pkg/storage/test/storage.go)、跨后端授权矩阵、二进制与 Unicode 往返、排序、分页和双连接竞争。 |
| AC-08 | 提交前回滚、确认提交后清理失败、提交应答丢失故障注入；从其他连接核对 tuple 与 changelog、连接淘汰与错误映射。 |
| AC-09 | 缓存开启且原条目未过期时完成同秒授予与撤权，记录三类时间并在原 TTL 内观察拒绝。 |
| AC-10 | 首行前/后续行阻塞的取消，以 `context deadline exceeded` 与连接池恢复为判据；与既有后端在相同执行路径下比较 ListObjects 行为。 |
| AC-11 | 握手与 Ping 的 3s 预算（1s 容差）且不执行 DDL；超时后不遗留后台写入；重复健康探测无原生内存或游标增长。 |
| AC-12 | 真库作业确认共享存储、Check、ListObjects、ListUsers 均真正执行；记录版本、平台、执行计划与备份恢复说明。 |

## 7. 延后事项与修订历史

跨数据库数据迁移、变更公共 API/授权算法、绕过部署互斥的多进程迁移均不属于首版。已落实：XuguDB 12.0.0 目标版本、可写入测试 schema、官方纯 Go 驱动 v1.0.16 及其四套集成与取消能力验证。仍待提供或确认：驱动再分发许可、独立可重置 fixture、amd64 与非 Linux 目标的真库链路、发布 CI、代表性查询计划与备份恢复说明。这些是发布前提，非已通过的能力。

| 日期 | 更新 | 确认证据 |
| --- | --- | --- |
| 2026-12-07 | 初版设计（XGC 驱动、CGO、专用镜像） | 范围 A 与规格 B 已在会话确认；设计 C 已由用户确认。 |
| 2026-12-08 | D4 改为专用前缀与按版本读取，不接管旧表 | 用户确认新决策。 |
| 2026-12-08 | 状态行、宪章结论与证据范围按实测更新 | AC-01、09 通过，AC-02/04～07 子集通过，AC-10/11 未通过。 |
| 2026-12-08 | D4 补充并发初始化的数据库内认领 | 离线覆盖认领竞争与等待接管；真库并发待测。 |
| 2026-12-09 | **D1 改为官方纯 Go 驱动、随普通构建分发；新增 D5 取消与超时**；第 5 节风险按新驱动重写 | 纯 Go 驱动四套集成 3919 子用例通过、阻塞行锁 1.008s 中断；用户确认确认点 A（完全替换、简化构建、修订 F001）与确认点 B（规格修订） |
