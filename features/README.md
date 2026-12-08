# SDD 特性目录

这里存放新功能的版本契约、规格、设计、QA 参考用例和任务记录。先按 [SDD 指南](../docs/SDD-Guide.md)选择热修、小功能或完整 SDD，不要求所有改动都创建全套文档。

**新版本第一次使用完整流程时**，先确认目标版本，再从[版本契约模板](_templates/release-contract.md)建立 `features/v<版本>/release-contract.md`。同版本后续功能读取并按需更新这份契约，不为每个功能另建版本契约。

```text
features/
  _templates/                  # 模板，不在此填写实际需求
  v<版本>/
    release-contract.md        # 此版本内的共享约束、归属与依赖
    <NNN>-<kebab-case-name>/   # 同一版本下不重复的三位编号及简短名称
      spec.md
      design.md
      test-cases.md
      tasks.md
```

**完整流程的建档顺序：**需求探索确认后，用[规格模板](_templates/spec.md)写验收标准；规格确认后，用[设计模板](_templates/design.md)记录方案。设计确认后先生成 [QA 参考用例](_templates/test-cases.md)，再用[任务模板](_templates/tasks.md)拆分实施。QA 参考用例不是已执行的测试证据。

已有设计和计划可以留在原处，由新规格链接；不要为迁移流程维护两份相同设计。目录存在或任务已勾选均不等于功能已交付，交付以实现和验证记录为准。
