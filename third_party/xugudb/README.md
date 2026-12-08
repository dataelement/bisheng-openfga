# 虚谷驱动（适配进行中）

本目录的驱动源码、头文件及两架构动态库由项目用户提供，用户确认可复制及随产物分发；供应商 SDK 具体版本、兼容矩阵仍待核实。源码模块尚未接入 OpenFGA，不能用于生产。严禁在公开记录中放入连接凭据。

本地交付文件 SHA-256：

- `lib/linux-amd64/libxugusql.so`：`31a9a2575f003c3ecc032e26d46e5088dc6977a6ebe444e3862280614439a623`
- `lib/linux-arm64/libxugusql.so`：`80a0a58bb6fef2589c679ddde318a95af0f3fa74d6a1b0d18803d15a093970cf`
- `include/xugusql.h`：`671bfba1da6b64bf71f3702e28830114f521b3f640ad918e47c6f4db3cd835e3`

ARM64 真库探测验证：未类型化 nil 和 `[]byte(nil)` 可写为 SQL NULL，含零字节的非空 BLOB 可逐字节读回；本 SDK 的空 LOB 绑定却读回 NULL。为避免静默混同，当前显式拒绝非 nil 的零长度切片，尚未支持非 NULL 空 BLOB，不代表已验证完整 OpenFGA 元组写入。`xugu_probe` 是显式测试标签，以 `XUGU_TEST_DSN` 注入凭据。连接探测仅做 Ping 和无数据的候选表检查；BLOB 变更探测另需 `XUGU_TEST_CREATE_PROBE=1`，仅在获准的 BISHENG schema 中创建并清理本次随机命名的 OpenFGA 测试表。禁止输出 DSN。

## 驱动构建验证（无数据库连接）

CGO 链接参数按目标架构选择 SDK：`linux/amd64` 使用 `lib/linux-amd64`，`linux/arm64` 使用 `lib/linux-arm64`；不再依赖或复制缺失的 `lib/linux` 目录。使用 Docker 运行专用验证脚本：

```bash
third_party/xugudb/verify_build.sh
```

脚本默认使用 `docker.m.daocloud.io/library/golang:1.26`，分别以 `linux/amd64` 和 `linux/arm64` 平台执行 `go test -run '^$'`，仅编译并加载 CGO 动态库，不连接真实数据库，也不读取任何凭据。可通过 `XUGU_GO_IMAGE` 覆盖镜像地址。若某架构镜像或本机仿真不可用，脚本会明确报告该架构失败并返回非零状态。
