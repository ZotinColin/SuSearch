# SuSearch

Windows x64 本地文档搜索工具。支持按文件名和正文检索 Office、PDF、TXT、Markdown、CSV 与 TSV 文件，预览命中的段落、页码和表格行列。

![SuSearch 中文检索与表格预览](docs/SuSearch.png)

- **单文件运行**　将 `ZColin_SuSearch.exe` 放在可写目录，双击启动并添加文档目录。
- **组合搜索**　`合同A 公司A` 匹配任一词，`合同A AND 公司A` 同时匹配，`“采购 合同”` 保留短语中的空格。
- **本地索引**　索引保存在程序旁的 `SuSearchData`，运行期间自动跟踪文件变更。

[使用指南](docs/使用指南.md) · [开发文档](docs/开发.md) · [技术选型与实测](docs/技术选型与实测.md)

© 2026 ZotinColin · [MITNC-1.0](LICENSE) · [第三方许可](docs/THIRD_PARTY_NOTICES.txt)
