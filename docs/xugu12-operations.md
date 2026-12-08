# 虚谷 12 后端：测试环境操作、验收与恢复

**状态：实验性，不用于生产。** ARM64 专用 CLI 已构建；在目标测试库上已通过 revision 5 首次迁移、只读重复迁移、独立模型校验和直接与条件关系的授权/撤权冒烟。实测范围为 Linux ARM64 + XuguDB 12.0.0；同秒缓存撤权在当前会话时区配置下通过，配置为 1 分钟的 ReadChanges 可见窗口经真实服务请求验证。尚未通过完整镜像、amd64 产物、真库四套验收；连接与读取取消仍无法在时限内停止，AC-10 未通过，`migrate` 仅有进程级预算止损。当前阻碍和执行证据见 [F001 实施记录](../features/v3.1.0/001-xugudb12-datastore/tasks.md) 与 [SDK 需求清单](xugu-sdk-cancellation-requirements.md)。

## 构建与接入

默认二进制不包含虚谷 SDK。专用镜像使用 [Dockerfile.xugu](../Dockerfile.xugu)，由具有对应平台权限的构建环境执行，例如 `docker buildx build --platform linux/arm64 -f Dockerfile.xugu -t openfga:xugu-arm64 --load .`。amd64 需另行构建验证，不能将 ARM64 的成功记录当作两架构结果。

三个 CLI 入口均使用 `OPENFGA_DATASTORE_ENGINE=xugu`。通过密钥机制设置 `OPENFGA_DATASTORE_URI`，其语法为分号分隔的 `IP=…;Port=…;DB=…;User=…;PWD=…;SCHEMA=…;CHAR_SET=UTF8;COMPATIBLE_MODE=MySQL;AUTO_COMMIT=on`。可单独使用 `OPENFGA_DATASTORE_USERNAME` 或 `OPENFGA_DATASTORE_PASSWORD` 覆盖对应字段。不要将实际 DSN 放进命令行、Git、工单或测试日志。

## 迁移前置条件和失败处理

1. 记录目标数据库小版本、SDK 版本、目标库和 schema，由 DBA 确认对象归属，备份目标对象并确认可恢复。所有发布和重试应走同一部署入口，避免同时提交多个迁移任务；CLI 自身也会用数据库内认领串行化同一 schema 的初始化（见下一节），但跨 schema 的编排、重试顺序仍由部署系统负责。
2. 只为虚谷迁移账号准备目标 schema 内建表、建索引和访问自有对象所需权限，无需授予 `SYS_*` 目录查询权。专用对象为 `OPENFGA_TUPLE`、`OPENFGA_CHANGELOG`、`OPENFGA_STORE`、`OPENFGA_ASSERTION`、`OPENFGA_AUTHORIZATION_MODEL` 和版本表 `OPENFGA_XUGU_VERSION`。无前缀旧表不参与迁移：不读、不改名、不复制数据。其他后端不改表名。
3. 执行 `openfga migrate --datastore-engine xugu`；`--version=0` 表示最新（5），不是清库。没有版本表时，仅在专用对象均不存在的情况下初始化，完成基线 DDL 后才记录 5。已是 5 时只读投影各专用对象的必需列，不读业务行、不校验目录索引签名，不重复执行 DDL 或写版本。对象冲突、缺列、权限或版本异常时停止；不得把读取错误一律当作对象不存在。若 DDL 中断，保存失败步骤，由 DBA 对照[基线定义](../assets/migrations/xugu/005_baseline.sql)和备份核对本次所建对象；不删他表、不手填版本号，不自动续建。旧方案查询目录时遇到的 E18012 是历史记录，不是新方案的授权前提。当前测试库的首次及重复迁移均已验证；双任务并发已由数据库内认领实现并离线覆盖，真库并发未实测。
4. 迁移成功才启动 `openfga run`。另进程运行 `openfga validate-models`，用已创建的 Store 和模型 ID 核对 JSON，不以退出码代替结果匹配。

## 同一 schema 的并发迁移

初始化的互斥由数据库本身承担，不依赖部署系统的锁：`openfga migrate` 在无版本表时先做只读预检，然后以 `CREATE TABLE OPENFGA_XUGU_VERSION` 作为认领。DDL 是原子的，因此同一 schema 上并发提交的两个任务中只有一个能建成该表并继续执行基线 DDL；另一个在 DDL 前转入等待，用 `--xugu-lock-wait`（默认 30s，可用环境变量 `OPENFGA_XUGU_LOCK_WAIT` 设置）限定预算，只重新读取版本标记，不写任何对象。

- 拥有认领的任务完成后记录 revision 5；等待方观察到 5 后只做只读列投影核对并以 0 退出，因此两个任务都以成功结束，最终只有一套结构和一条基线记录。
- 等待预算内未观察到 revision 5 时，等待方以非零退出并提示人工核对；它不清理标记、不补写版本、不续建对象。
- 版本表存在但没有记录（认领后中断）时，后续任何任务都不会接管，只等待并最终报错，需 DBA 按备份与该表内容人工判断。`--xugu-lock-wait=0` 表示发现认领被占用时立即退出，不等待。

数据库内认领只覆盖同一 schema 的 `openfga migrate`；若同时用其他工具对该 schema 执行 DDL，互斥不再成立。真库双任务并发场景用 `make test-xugu-migration` 在空的可销毁 schema 上验证（见下节），共享测试库不能作为该用例的环境。

## 集成验证与发布限制

在已迁移、获准写入的测试 schema，注入 `XUGU_TEST_DSN` 并显式设置 `XUGU_SMOKE=1` 后，可运行 `make test-xugu-smoke`。它使用一个新 Store 验证直接授权/撤权、三类查询、ReadChanges 及独立 CLI 模型校验，最后软删除 Store（不承诺物理清空历史记录）。这个入口不要求把共享 schema 标为可销毁。

`make test-xugu-integration` 会写入测试 Store、模型、关系和断言。**只用于已预迁移、获准写入的独立可销毁测试环境**；在该专用作业内注入 `XUGU_TEST_DSN` 并设置 `XUGU_TEST_DISPOSABLE=1`。该作业不负责迁移或清空库，也不得用共享业务 schema 替代专用环境。检查共享存储、Check、ListObjects、ListUsers 四套均有实际通过的子用例。

在 Linux（amd64/arm64、启用 CGO）上运行 `make test-xugu-handshake` 可单独复核连接预算，只使用本地回环测试端点，不接收真实数据库凭据，也不需要已迁移 schema。该用例现在通过，但**通过的含义仅限于**：`migrate` 在预算（实测 3.11s，预算 3s）内返回 `ErrXuguConnectBudget` 并非零退出，因此绝不会在该次运行中执行 DDL。它**不**证明原生握手已停止——SDK 没有中断原语，被遗弃的 socket 与线程只能由进程退出回收。因此该用例不是 AC-11 通过证据，详见[供应商需求清单](xugu-sdk-cancellation-requirements.md)。

TC-XG-004 的双任务并发迁移需要**一个空的、专用的可销毁 schema**，不能复用已迁移的测试库。注入 `XUGU_TEST_DSN` 指向该 schema，并设置 `XUGU_MIGRATION_CONCURRENCY=1`、`XUGU_TEST_DISPOSABLE=1` 后运行 `make test-xugu-migration`。用例先用迁移自身的探测确认六个专用对象都不存在，不满足即拒绝运行，避免在已迁移 schema 上误判成功。它依次验证：空 schema 上两个任务并发初始化（恰好一套基线、一条 revision 5，另一任务或等待后只读复核、或在 DDL 前报认领被占用）、已完成后并发调用只读、以及删除版本记录模拟中断后不被接管。测试成功时删除自己创建的专用对象以便重跑；若基线未通过则保留现场供检查。

已复现的限制：SDK 不提供取消或超时能力（详见[供应商需求清单](xugu-sdk-cancellation-requirements.md)）。TCP 已接受但握手不应答时，原生握手会一直阻塞。`migrate` 现用进程级预算止损：到达 `--timeout` 即返回 `ErrXuguConnectBudget` 并非零退出，期间不执行任何 DDL；但底层调用是被**遗弃**而非中止，socket 与线程由进程退出回收。因此：

- 运维可以依赖"`migrate` 不会超过预算继续建库"，这已实测。
- 不能依赖"连接或请求已在预算内释放"。服务端查询与读取取消仍无法在时限内停止，AC-10 保持未通过；外部 watchdog 只是观测或止损，不是通过依据。

缓存撤权、真实连接故障回收及非 NULL 空 BLOB 的兼容限制亦应按[功能规格](../features/v3.1.0/001-xugudb12-datastore/spec.md)单独验收。

## 行锁等待上限（opt-in，未验证）

SDK 唯一可用的超时类参数是连接串字段 `LOCK_TIMEOUT`，它限制服务端行锁等待。厂商未在文档中说明该参数的取值单位与作用范围（导出符号与头文件均无相关声明，仅动态库内出现该键名），因此：

- 默认关闭。只有设置 `OPENFGA_XUGU_LOCK_TIMEOUT=<值>` 时才写入 DSN，三个入口与迁移共享该设置。
- 写入前按凭据同样的规则校验取值，拒绝分号、引号、花括号、控制字符及 `IPS=`，避免 DSN 字段注入。
- 它只作用于服务端行锁等待，**不能**替代握手或网络读的取消能力，也不能让阻塞的原生调用提前返回。

放开前需在真库确认单位与生效范围：

```bash
XUGU_TEST_CREATE_PROBE=1 XUGU_TEST_DSN='…' \
go test -tags xugu_probe -run '^TestLockTimeoutBoundsRowLockWait$' -v ./third_party/xugudb/go-driver-xugudbsql
```

该探测先建立对照（不配置时无界等待），再用 `LOCK_TIMEOUT=2` 观察报错耗时，据此判断单位是秒还是毫秒。探测会创建并删除本次随机命名的 `OPENFGA_LOCK_*` 表；结果记录到[任务](../features/v3.1.0/001-xugudb12-datastore/tasks.md)后方可评估是否在生产启用。
