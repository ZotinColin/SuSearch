# 安装与连接 SuSearch

只安装软件时执行第一节，安装后不自动添加目录或开启 MCP。只安装 Skill 时执行第二节。用户要求接入 Agent 时，先在当前客户端查找 `susearch`，能调用 `index_status` 就复用已有连接，直接验收。缺少客户端连接时按第三节配置。

## 1. 安装 Windows x64 软件

- 先找正在运行的 SuSearch、托盘图标、开始菜单或用户指定的便携目录。已有可用版本就复用。升级前从托盘退出，保留原目录中的 `SuSearchData`，其中包含设置和可还原的文档正文。
- 用户提供了文件时先核对来源、文件名和版本。需要下载时使用 [SuSearch 官方发行页](https://github.com/ZotinColin/SuSearch/releases/latest)。可用 PowerShell 的 `Get-FileHash -Algorithm SHA256` 与对应版本、对应附件的 SHA-256 核对。校验不符就停止安装。
- **安装版**优先用于当前用户。运行 `ZColin_SuSearch_Setup.msi`，按向导安装，确认 `%LOCALAPPDATA%\Programs\SuSearch\ZColin_SuSearch.exe` 存在并能从开始菜单打开。
- **便携版**把 `ZColin_SuSearch.exe` 放在当前用户可写、可长期保留的私人目录，直接打开。无需同时安装两种版本。正常使用不需要管理员权限。
- 用户要求建立索引时，只添加指定目录。若未指定范围，先询问需要搜索的目录。JSON、SQL、日志、配置和源码默认关闭，在「设置 → 索引文件类型」中按需勾选并应用。用已知文件名在窗口中试搜。按 F12 查看进度和未索引格式。

## 2. 让客户端发现 Skill

已能调用 `$susearch` 时跳过。需要为 Codex 安装时，从[仓库中的 Skill 目录](https://github.com/ZotinColin/SuSearch/tree/main/skill/susearch)取得整个 `susearch` 文件夹，保留 `SKILL.md`、`agents/` 和 `references/`。按[Codex 的 Skill 目录约定](https://developers.openai.com/codex/skills/)放入当前用户的 `~/.agents/skills/`，最终入口应为 `~/.agents/skills/susearch/SKILL.md`。保留已有的本地修改。若列表没有刷新，重启客户端后查找 `$susearch`。

## 3. 连接当前桌面进程

1. 确认 MCP 客户端与 SuSearch 在同一 Windows 主机运行。提前说明共享范围，持有令牌的客户端能读取所有已索引目录中启用类型的路径和正文，客户端可能把结果传给外部模型。确认用户同意这一范围后再开启。
2. 在 SuSearch 中按 Ctrl+,，进入「Agent / MCP」，开启「允许本机 Agent 检索」。确认显示「运行中」。按用户偏好设置开机自启动和关闭时隐藏到托盘。服务随桌面进程运行。
3. 在客户端添加名为 `susearch` 的 **Streamable HTTP** 服务，地址为 `http://127.0.0.1:17326/mcp`。使用 Bearer 认证。请用户点击「复制令牌」，直接在本机填入客户端的令牌栏或环境变量。不要让用户把令牌发到对话，也不要把它写入 URL、仓库、日志或命令历史。
4. 对 Codex，可点击「复制配置」，将下列内容合并到当前用户的 `~/.codex/config.toml`，若设置了 `CODEX_HOME` 则使用其下的 `config.toml`。已有同名表时只更新对应项，保留其他服务和配置。使用 URL 连接，移除同一服务旧的 stdio 启动命令及参数。

```toml
[mcp_servers.susearch]
url = "http://127.0.0.1:17326/mcp"
bearer_token_env_var = "SUSEARCH_MCP_TOKEN"
```

在 Windows 的「编辑帐户的环境变量」中将用户变量 `SUSEARCH_MCP_TOKEN` 设为复制的令牌，不加 `Bearer` 前缀。用户变量可被同一账户下的其他进程读取，也可仅给客户端进程设置变量。重新启动客户端及其启动终端，让新变量生效。详见 [Codex MCP 配置](https://developers.openai.com/codex/mcp/)。

## 4. 验收与排障

- 发现 `index_status`、`search_documents`、`read_document` 后，先用 `index_status({})` 确认服务响应。再用用户指定的已知文档试搜，通过命中 ID 和游标核对一段正文。若无可测试文件或当前会话无法刷新工具，分别报告已完成步骤和未验证项。
- 连接失败时检查托盘、开关、端口 17326 及完整 URL。容器、远程主机中的回环地址通常指向客户端自身。不要改成对外监听或启动第二份 SuSearch。
- 遇到 401，确认客户端已加载正确令牌。403 时检查 Host 和 Origin。429 时减少并发，稍后重试。服务最多并发处理两次请求。
- 退出程序后监听停止。关闭 MCP 开关会撤销令牌，再开启时需更新客户端。排障时不要随意切换开关。
