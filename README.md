# SuSearch

Windows x64 本地文档搜索工具。支持按文件名和正文检索办公文档、PDF、邮件、网页、配置与源码，可按类别选择索引格式，预览命中的段落、页码和表格行列。

![SuSearch 中文检索与表格预览](docs/SuSearch.png)

- **安装或便携运行**　[下载 Windows x64 版](https://github.com/ZotinColin/SuSearch/releases/latest)。选择 MSI 安装到当前用户，或把单文件 EXE 放在个人可写目录。
- **组合搜索**　`合同A 公司A` 匹配任一词，`合同A AND 公司A` 同时匹配，`“采购 合同”` 保留短语中的空格。
- **本地索引**　索引保存在程序旁的 `SuSearchData`，运行期间自动跟踪文件变更。
- **Agent 检索**　可[交给 Agent 安装和配置](docs/MCP.md#交给-agent-配置)。[SuSearch Skill](skill/susearch/SKILL.md) 指导 Agent 使用本机 MCP 检索和引用文档。MCP 默认关闭。

[使用指南](docs/使用指南.md) · [开发文档](docs/开发.md) · [技术选型与实测](docs/技术选型与实测.md)

© 2026 ZotinColin · [MITNC-1.0](LICENSE) · [第三方许可](docs/THIRD_PARTY_NOTICES.txt)
