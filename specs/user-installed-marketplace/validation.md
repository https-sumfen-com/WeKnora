# 个人市场安装验收与发布记录

## 最新状态：旧入口与 @ 技能修复已上线（2026-12-08 17:56，北京时间）

本轮仅更新 frontend 至 `2026.12.08.3`，镜像为 `172.16.1.122/weknora/weknora-ui@sha256:602a172c810921c270365a83219998e2e071ed244bcae602dc21cea1696b2fff`。正式 allocation `3456817e-5c69-f9c6-32bc-592f43c49e4c`，deployment `7d9063a1-963d-8c0f-8cc0-0d028bd43e7e` successful，重启 0。frontend/app/docreader 的 Consul 检查均 passing。

- 旧 `/platform/toolbox/skills?sandboxId=...` 受管配置链接先校验配置归属，再自动转到无沙箱参数的个人市场。旧技能页与受管沙箱面板共用个人安装界面，市场按钮统一为“安装到我的账户”；自定义管理员入口不再提供受管沙箱作为可写安装目标。
- 智能体编辑器使用当前账户的可执行技能，不再拿空间目录安装状态判断个人技能。聊天 `inherit`/未配置模式与后端执行策略对齐；显式 `none`、`selected` 和 Lite 的限制不放宽。
- 真实登录浏览器安装农事日历于 **17:48:55** 返回 HTTP **201**（请求 `iWDvd4PDYNBS`），成本分析于 **17:49:22** 返回 HTTP **201**（请求 `js6Q4xVUQzdc`）。两条记录属于同一当前账户，页面个人安装数由 1 变为 3。复核最近 12 分钟日志：个人安装 201 两次、个人安装错误 0、旧安装接口 403 为 0；不等于取消后端对非法旧接口请求的保护。
- 上线后浏览器实测旧受管链接自动清除 `sandboxId` 并显示个人市场；智能推理对话的 `@` 菜单显示 `crop-calendar-planner`、`farming-cost-profit-analyzer` 及原已安装的 `crop-disease-diagnosis`。选择农事日历后正确生成技能标签。未发送收费模型请求，也未修改模型或智能体配置。
- 相关测试共 63 项通过，类型检查与生产构建通过。新增回归覆盖旧链接跳转、真实组件安装动作的个人 API 请求、切换账户、受管面板不启动旧安装流程，以及 `@` 继承、筛选和规范技能名。
- 独立前端 canary `c0adfcd1-a863-82a1-9570-8a3066dd45d8` 先通过首页摘要、14 项资源 HTTP 200 检查：13 项静态文件逐字节匹配构建，动态 `/config.js` 与旧正式环境一致。正式注册前通过只读活动任务检查，并使用 JobModifyIndex 防止覆盖并发修改。canary 已 Stop、未 Purge；原 Job 私有备份和日志保留在服务器受保护运维目录。
- app allocation 仍为 `fcbe6b45-e752-0af2-8da8-e884e4984a99`，docreader 仍为 `fea3b8e8-23cf-065e-4535-1d1b73b299e9`，均重启 0；数据库、Rootless 沙箱、原 Docker/WebODM、主机 Nginx 和其他业务 Job 均未变更。没有读取浏览器 Token 或使用旧聊天中的 Bearer Token。

公网 `/platform/toolbox/skills`、`/platform/creatChat` 均 HTTP 200 且首页内容匹配本次构建（SHA256 `8d30ee5559b71357d437cf709823e30a5ff3704eb4b5b4e3c3cf4d047c08345a`）。公网根路径 `/` 的代理问题仍未处理；真实模型执行和产物下载仍待后续验收。此次修复未新增连接器授权，也不把安装成功当作执行或下载成功。

## 个人安装初次发布记录（2026-12-08，以下为历史快照）

代码和内网上线已完成，但尚未完成全部业务验收。发布检查时公网首页返回 502，公网个人安装 API 未登录返回预期的 401；不能据此认定登录安装或网页下载已验证。随后用户点击旧“安装到沙箱”入口返回 403，尚未修复该入口的交互。

| 组件 | 新版本 | 正式 allocation |
| --- | --- | --- |
| app | `2026.12.08.3` | `fcbe6b45-e752-0af2-8da8-e884e4984a99` |
| frontend | `2026.12.08.2` | `3becd44b-6949-e868-a9c5-3e21c4b81317` |
| sandbox | `2026.12.08.3` | 按个人会话创建 |

正式 Job 使用固定 digest，完整镜像清单与原 Job 备份保存在 SR850 的受保护运维目录，不把含环境凭据的 Job 写入仓库。app/frontend 部署均 successful、0 次重启。docreader allocation `fea3b8e8-23cf-065e-4535-1d1b73b299e9` 未变。

## 功能与权限

- 平台仅提供运行环境，不静默安装技能。发布后检查个人安装记录数为 0、平台默认技能数为 0。
- 30 个纯指令技能走个人安装接口，无须选择沙箱；保存安装时的指令及内容摘要，不修改共享镜像。
- 连接器按个人账户生成私有服务，凭据加密；读取、工具调用、连接缓存、OAuth 和目录快照均检查所有者。当前 17 个 HTTP/SSE 模板可进入安装流程，实际调用仍需要有效网关及个人授权；3 个 stdio 模板明确拒绝，不在应用主机执行命令。
- 同账户切换空间保留安装关系；空间仍限制执行权限。旧工作区自定义管理与平台受管配置保护保留，未批量迁移既有自定义资源。

## 验证结果

- 前端类型检查、12 项相关测试、生产构建通过；首页与构建产物逐字节一致，引用的 13 个静态资源均 HTTP 200。
- Linux 后端 11 个相关包完整回归通过：types、repository、service、handler、mcp、middleware、database、sandbox、skills、tools、router。仅跳过既有 `TestWeKnoraAssistantTakesWorkspaceRerankModel`：用户原 YAML 指定 rerank 模型，与旧断言不符，未覆盖用户配置。
- 双账户接口测试覆盖同空间隔离、幂等安装、猜测 ID、伪造所有者、卸载、加密失败、SSRF 和 stdio 拒绝；失败不留下部分安装。
- 新空白运行镜像的真实 Docker 验收通过：两个空间、三个账户/会话独立容器；命名技能执行生成日历和成本 CSV，读取内容正确。A 卸载后旧会话无法再调用该命名技能，B 仍可调用；历史产物保留，取消 A 不停止 B。此项不是生产模型对话或浏览器下载验收。
- PostgreSQL 137 迁移先在隔离 schema 的事务内验证并回滚，业务表不参与预检。正式升级后版本 137、dirty=false，个人表与 MCP 所有者列均存在。SQLite 升级至 53 通过。

## 发布与保护

使用 Debian 12 / GCC 12 / Go 1.26 / CGO 与原 `anydoc` 标签构建，保留现网运行库兼容性。编译容器补齐 SQLite 开发头文件，未安装到业务主机。

独立 canary 使用新 SQLite、内存队列，不复制生产数据库、Redis、存储或模型凭据；健康及迁移检查通过后才切换正式应用。切换前 Redis PING 正常、对话 live-run 与 Asynq 活动任务均为 0。临时 canary 已 Stop，未 Purge。

SN550-10 原 Docker 进程、daemon.json 与 6 个原容器的启动时间、重启次数均与基线一致。两项临时测试容器已清理，验收日志与源码保留；编译缓存容器已停止。

回退不得直接使用忽略 owner_user_id 的旧程序；app 已关闭自动回退旧镜像，保留所有者检查的前向修复才是安全恢复路径。down SQL 保留数据，不代表旧二进制兼容。

## 尚待验收与已知情况

1. 内网 `http://172.16.1.122:18080/` 正常；公网 `https://knowage.sumfen.com/` 为 Nginx 502，但公网个人安装 API 为预期的未登录 401。生物所 DNS 将该域名解析到 `120.78.235.152`；本仓库、已检查的 SR850 Nginx 与 Nomad Job 中未找到对应入口配置。未擅自修改未知共享代理，已向用户询问配置或连接位置。
2. 用户需要刷新页面，从市场安装“作物全生育期农事日历”和“种植成本核算与亩产效益分析”，再进行真实登录对话和下载测试。
3. 集成测试触发现有空闲清理机制，回收了旧测试会话的一个 900 秒空闲沙箱；其临时目录不可恢复。已复核原日历 CSV 的持久化资源记录仍 active/persistent、218 字节且下载绑定保留，未据此宣称网页下载已验证。

## 用户点击安装后的只读复核（2026-12-08，北京时间）

16:34:22、16:38:21、16:38:28 和 16:39:37 的安装请求均调用旧接口 `POST /api/v1/skills/catalog/:id/install`，请求体含 `sandbox_config_ids`，目标为受管平台配置。日志明确返回 HTTP 403 / code 1002：“平台默认技能由平台统一发布，空间不能安装或改写”。只读查询确认个人安装记录总数仍为 0；未发生成功的个人安装。

这是旧空间沙箱镜像安装流程触发保护规则，不是 Redis 或 Docker 通信异常。新市场入口为 `/platform/toolbox/skills`，按钮“安装到我的账户”调用 `POST /api/v1/marketplace/personal/skill/:marketplace_id`，仅提交 `{ "inputs": {} }`。纯指令技能安装只保存个人快照，不启动容器或修改共享镜像。

旧自定义管理界面仍暴露“安装到沙箱”，需后续补齐入口区分、禁用说明或个人安装引导；不能直接解除平台受管配置的后端写保护。本轮只读复核没有修改服务、安装数据或共享智能体配置。

## 提交归档复核

- 复跑 `cd frontend; npm.cmd run type-check`：通过。
- 复跑 `npm.cmd test -- src/config/toolbox.test.ts src/stores/editorResourcesPlatformDefaults.test.ts src/views/toolbox/custom/personalMarketplace.test.ts`：9 项通过。
- 6 个 `scripts/sws/*.py` 通过 AST 语法检查，未执行部署脚本。
- 本机无 Go 命令，本轮未重新运行后端测试；前述 Linux 回归与真实容器结果为此前发布验收记录。
- 原有 `config/builtin_agents.yaml` 模型覆盖与 `.old.261113` 备份留在工作区，不纳入本次功能提交。不推送远端，不再次部署。

### 测试覆盖与续办

| 规则 | 现有证据 | 尚未完成 |
| --- | --- | --- |
| 普通成员个人安装、幂等及跨账户拒绝 | `internal/handler/personal_marketplace_test.go`、`internal/application/repository/personal_marketplace_test.go` | 生产网页登录安装 |
| 卸载撤权、会话固定及其他账户不受影响 | `internal/application/service/personal_marketplace_test.go`、已记录的真实容器验收 | 生产用户模型对话、CSV 下载 |
| MCP 私有服务、凭据缓存和 OAuth 隔离 | `internal/mcp/personal_marketplace_test.go`、handler/repository 个人市场测试 | 真实连接器网关与个人授权联调 |
| 平台配额、可写空间和 TLS 凭据边界 | `internal/sandbox/platform_docker_client_test.go`、既有 Rootless 基线 | 证书到期前受控续期 |
| 新市场无沙箱参数、切换账户不泄露旧响应 | `frontend/src/views/toolbox/custom/personalMarketplace.test.ts` | 旧“安装到沙箱”入口引导与回归用例 |
| 安装请求体不写入日志 | `internal/middleware/personal_marketplace_test.go` | 无新增未实现用例 |

旧入口和公网代理为未完成项，不应因归档关闭；续办以 [实施清单](tasks.md) 为准。
