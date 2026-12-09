# 虚谷 SDK 缺失能力清单：取消与超时

面向 SDK 提供方。本文说明 OpenFGA 虚谷 12 后端无法在当前 SDK 上闭合的验收项、已核实的证据，以及需要的接口契约。生产接入状态见 [F001 实施记录](../features/v3.1.0/001-xugudb12-datastore/tasks.md)。可直接发给供应商的版本：[邮件草稿](xugu-sdk-cancellation-requirements-email.md)。

## 1. 结论

手上的 SDK 是 **XGC** 接口（`XGC_*`，66 个导出符号）。虚谷官网 [XGCI 开发手册](https://docs.xugudb.com/content/development/xgci/xgci) 记载的 C 接口是另一套 **XGCI**（`XGCI*`，40 个接口），官网没有 XGC 的任何页面。两套接口在官网和二进制上都可确认是独立实现：我们的 `libxugusql.so` 导出 0 个 `XGCI*` 符号。

由此得到两条结论：

1. **取消能力在整个产品线都不存在。** XGCI 的 40 个接口中没有 cancel/interrupt/abort，[错误码表](https://docs.xugudb.com/content/development/xgci/error) 也没有任何"已取消/已中断"错误码。这不是 XGC 版本落后的个别问题，而是设计上缺失。AC-10（读取在首行前或后续行阻塞时于预设时限内停止并回收连接与游标）因此无法实现。
2. **超时能力在 XGCI 已有、在 XGC 没有（已实测确认）。** 官网明确列出 `XGCI_ATTR_SESS_TIMEOUT`（收发数据超时时间）与 `XGCI_ATTR_SESS_LOCKTIMEOUT`（加锁超时）。XGC 头文件没有任何超时属性，且属性编号缺 10 号（9＝LOB、11＝自动提交之间）。在 XuguDB 12.0.0 真库上探测该空缺编号，读与写都被拒绝：`GetAttr(10)` 返回 `[EC0103]unknown attribute type`，`SetAttr(10)` 返回 `[EC0104]un-supported attribute type`。因此 XGC 完全没有会话级收发超时，缺的是暴露而非实现能力——这是可以要求补齐的具体事项。

因此 AC-11 只能做到"调用方按时返回并不执行 DDL"，无法做到"底层调用已停止"。

## 2. 接口谱系与证据

| 核查 | 结果 |
| --- | --- |
| 官网 C 接口文档 | 只有 XGCI（`XGCIHandleAlloc`/`XGCISessionBegin`/`XGCIExecDirect` 等 40 个），无 XGC 页面 |
| 官网 XGCI 超时属性 | `XGCI_ATTR_SESS_TIMEOUT`＝收发数据超时时间；`XGCI_ATTR_SESS_LOCKTIMEOUT`＝加锁超时（均在 `XGCIHandleAttrSet` 下，`ValuePtr` 为 int32） |
| 官网 XGCI 取消接口 | 40 个接口全部列出，无 cancel/interrupt/abort/close-cursor 之外的中断入口 |
| 官网错误码 | 有 `E32201`（不支持的属性项）、`E32215`（会话属性类型尚未支持）等；**无任何取消/中断类错误码** |
| 官网 JDBC 连接参数 | `lock_timeout`=`lockTimeout`＝最大加锁等候时间；`connect_timeout`=`sockeTimeOut`＝socket 超时时间（默认 3600，标注支持版本 V12.2.0） |
| 官网 ODBC 示例 | `LockTimeout=60000`，示例值表明驱动层单位为**毫秒** |
| 官网服务端参数（`xugu.ini`） | `nio_timeout`＝网络读写超时（秒）；`login_timeout`＝登录超时（秒）；`def_lock_timeout`＝默认等候加锁最长时间（秒）；`ddl_timeout`＝DDL 加锁超时（毫秒） |
| 我们的 `xugusql.h`（441 行） | 无 cancel/abort/interrupt/kill；`XGC_SetAttr` 属性编号仅有 1–9、11、12、61–66，**10 号缺失**（正处在 9＝LOB 与 11＝自动提交之间） |
| 属性 10 真库探测（XuguDB 12.0.0） | `GetAttr(10)` → `[EC0103]connection attribute type get error,unknown attribute type`；`SetAttr(10)` → `[EC0104]connection attribute type set error,un-supported attribute type`。该编号不是超时项，XGC 无会话级收发超时 |
| `nm -D --defined-only` | 66 个 `XGC_*`，0 个 `XGCI*`；导出与头文件完全一致，无隐藏接口 |
| `nm -D -u`（导入符号） | 网络相关仅 `socket`/`connect`/`recv`/`send`/`setsockopt`；**无** `select`/`poll`/`epoll_wait`、**无** `shutdown`、**无** `pthread_kill`/`signal`/`setitimer` |
| 动态库字符串 | 超时相关仅有 `LOCKTIMEOUT`/`LOCK_TIMEOUT`；无 socket 超时连接串键 |
| 行为实测 | 对端接受 TCP 后不发字节，`XGC_OpenConn` 阻塞超过 `migrate --timeout`；外部 watchdog 在 6.03s 强杀 3s 预算的运行 |

导入符号这一项值得单列，因为它把两件事从"没找到"变成了"不可能"：

- 只有阻塞的 `recv`/`send`，没有 `select`/`poll`/`epoll_wait`，所以库内无法用"带超时的等待"来限时。
- 没有 `shutdown`，也没有 `pthread_kill`/`signal`，所以**没有任何机制能从另一线程让卡在 `recv` 的调用返回**。取消功能在这个二进制里不可能凭空实现，必须由供应商加代码。

反之，`setsockopt` 已经导入，说明通过 `SO_RCVTIMEO`/`SO_SNDTIMEO` 增加收发超时是一个小改动，不需要重构 I/O 模型。

## 3. 需要的能力

按对验收的价值排序。任一项缺失都会让对应 AC 保持未通过。

| 优先级 | 能力 | 建议形态 | 依据与用途 |
| --- | --- | --- | --- |
| P0 | 收发数据超时 | 在 XGC 暴露与 `XGCI_ATTR_SESS_TIMEOUT` 等价的 `XGC_SetAttr` 属性，内部用已导入的 `setsockopt` 设 `SO_RCVTIMEO`/`SO_SNDTIMEO` | 官网 XGCI 已有该属性；XGC 缺失（属性 10 实测返回 `EC0103`/`EC0104`）。AC-11 的连接与运行期停滞 |
| P0 | 执行中断 | 线程安全入口，例如 `XGC_Cancel(void** conn)`，内部对已导入的 `socket` 调用 `shutdown(SHUT_RDWR)`，使另一线程阻塞中的 `XGC_ExecwithDataReader`/`XGC_ReadNext` 返回可区分错误 | 现无 `shutdown` 导入，需供应商加；AC-10 首行前与后续行取消 |
| P1 | 语句超时 | 会话或语句级执行超时 | 服务端慢查询兜底，减少对上层看门狗的依赖 |
| P1 | 中断后的资源语义 | 明确中断后结果集句柄、游标、连接的可用状态与释放顺序 | AC-10：连接与游标回到基线，小连接池可继续服务 |
| P2 | 线程安全声明 | 连接句柄能否被多线程并发调用、哪些入口可并发 | 决定上层能否安全实现中断 |
| P2 | `LOCK_TIMEOUT` 是否生效 | 明确秒还是毫秒、作用范围与默认值 | 已在 XuguDB 12.0.0 实测无效（连接串三种写法与 `SET lock_timeout TO 2` 均无法限制行锁等待，对照证明锁被持有），故本端未接入；需贵方确认该字段语义或提供可用机制 |
| P2 | XGC 接口的文档与支持状态 | XGC 是否为受支持接口、是否将被 XGCI 取代 | 官网无 XGC 文档，影响长期选型 |

## 4. 交付后如何验收

拿到上述能力后，按现有用例判据复测，无需重写：

| 目标 | 用例 | 判据 |
| --- | --- | --- |
| AC-11 连接预算 | `make test-xugu-handshake`（`TestXuguHandshakeTimeout`） | 3s 预算、1s 容差内返回**可区分**的超时错误，且不再需要遗弃调用 |
| AC-10 读取取消 | TC-XG-013（首行前/后续行阻塞）、`TestXuguCompositeReadForUpdate` 的取消变体 | 存储层因取消返回错误而非截断；连接与游标恢复至基线；小连接池可继续完成新请求 |
| AC-11 健康探测 | 重复探测的原生内存与游标观测 | 无持续增长 |

复测时须记录 SDK 版本、库哈希与目标数据库小版本；仅在新版本上验证，不能推断旧版本具备该能力。

## 5. 能力交付前的现状

不新增任何"看起来通过"的结论：

- `migrate` 有进程级预算：到达 `--timeout` 返回 `ErrXuguConnectBudget`，期间不执行 DDL。实测 3.11s（预算 3s）。该错误明确表示原生调用**被遗弃**，由进程退出回收。
- 服务端查询、读取、写入取消**未实现**，AC-10 保持未通过；上述预算对长生命周期进程无效，不得移植为服务存活手段。
- `LOCK_TIMEOUT` 字段经实测无效（2026-12-09，XuguDB 12.0.0：连接串三种写法与 `SET lock_timeout TO 2` 都无法限制行锁等待，对照证明锁确实被持有），故未接入任何配置项，也不读取该字段；需要限制加锁等待请用服务端 `def_lock_timeout`。
- 官网给出的服务端参数 `nio_timeout`、`login_timeout` 可由 DBA 侧限制网络读写与登录握手，是**不依赖 SDK 变更**的缓解手段，但它只让服务端主动断开，客户端仍要等下一次 `recv` 返回，且在服务端完全无响应时无效。不能替代 §3 的 P0 项，也不能据此判定 AC-10/AC-11 通过。详见 [运维手册](xugu12-operations.md)。
