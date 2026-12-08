# Marketplace 运行条件与沙箱接入计划

更新：2026-12-08 已根据用户指定的 `sws-server-ops` 完成生物所 Nomad/Consul 与 SR850 的只读核实。下文环境“未验证”描述属于初次市场审查阶段；最新服务器状态、部署选择和验收步骤以 [生物所现网实施方案](sws-weknora-sandbox-deployment-plan.md) 为准。

## 结论与检查范围

本次只读检查了 `marketplace/`、市场安装页面、技能加载链路、MCP 客户端及部署文档；未安装依赖、启动沙箱、调用第三方农业系统或修改业务代码。以下“当前状态”来自仓库和本机，不代表线上环境。

**要通过当前 WeKnora 的技能功能使用这些 skills，标准服务端部署需要配置可用沙箱并完成技能安装；但 MCP 连接器不依赖该沙箱，它们需要独立可用的 MCP 服务。仅安装沙箱，不能让目前所有市场条目立即可用。**

依据：技能的正式使用路径是“配置沙箱 → 注册技能目录 → 安装到沙箱 → 智能体选择沙箱和技能 → 智能推理对话”（`website-docs/03-features/22-skills-sandbox.md:7`、`:9`、`:10`）。MCP 使用独立连接管理器和 HTTP 传输（`internal/mcp/manager.go:95`、`internal/mcp/client.go:271`）。

## 1. 市场现有资产

文件清点结果：30 个 skill 目录、20 个 MCP 模板目录；共 30 份 `SKILL.md`、30 份 skill `manifest.json`、20 份 `mcp.json` 和 50 个图标。每个 skill 目前恰好只有 `SKILL.md`、`manifest.json`、`icon.svg`，没有可执行脚本、`requirements.txt`、`package.json`、测试样例或参考数据。MCP 目录只有 JSON 模板和图标，没有这 20 个服务的后端实现。

| 资产 | 当前内容 | 运行前提 |
| --- | --- | --- |
| 30 个 skills | 领域分析步骤、输入要求、输出格式与安全约束 | 按正式技能机制注册并安装到选定沙箱，智能体启用技能；实际计算另需程序、依赖和数据 |
| 17 个 HTTP MCP 模板 | 全为 `http-streamable`，`url` 全为空 | 准备真实 MCP 服务地址、所需授权；连接测试、同步工具后供智能体使用 |
| 3 个 stdio MCP 模板 | `npx` 启动 npm 包的配置 | 与当前客户端不兼容；需另部署原生 HTTP 服务或经验证的 stdio→HTTP 适配服务 |

现有 skill 大部分属于**指令型技能**，并不等于已经实现的数据分析软件。例如农事日历只要求输出 Markdown 表格（`marketplace/skills/crop-calendar-planner/SKILL.md:20`）；成本核算给出核算流程和不得虚构数据的约束（`marketplace/skills/farming-cost-profit-analyzer/SKILL.md:20`、`:35`）；方差分析要求提供 R/Python 代码，但包内并无统计程序（`marketplace/skills/agronomy-anova-stats/SKILL.md:18`、`:24`）。

因此，纯文字建议可以由模型依据指令完成；如果目标是读取 CSV、真实执行 ANOVA、生成 XLSX/图表，则必须让智能体实际调用沙箱代码，不能把模型写出的代码或数值当作已运行结果。作物模型率定包提及 WOFOST/DSSAT/APSIM/AquaCrop，并不自带这些模型、品种参数或许可（`marketplace/skills/crop-model-calibration/SKILL.md:15`、`:22`）。

## 2. 为什么 skills 仍要走沙箱安装

`marketplace/` 是**只读的展示与分发源**，不是自动执行目录。后端列目录，前端下载技能 ZIP，再调用正式目录注册接口；无沙箱时仅保存到空间目录，不会完成运行环境安装（`marketplace/README.md:3`、`:12`；`frontend/src/views/toolbox/custom/SkillMarketplacePanel.vue:546`、`:560`）。`manifest.json` 与图标在 ZIP 打包时被剔除，本批技能安装包实际主要就是 `SKILL.md`（`internal/handler/custom_marketplace.go:574`）。

运行时按智能体/会话绑定的沙箱配置加载已安装技能；配置 ID 为空时不注入该批技能，且技能镜像必须有效、安装行已启用并有可用版本（`internal/application/service/session_agent_qa.go:570`；`internal/application/service/tenant_skill_effective.go:89`、`:105`、`:121`）。因此“市场看得到”“目录已注册”“安装 ready”“智能体能用”是不同状态。

需保持一个细节：技能说明的读取本身不一定要启动沙箱进程，源码允许从已存储技能包提供说明（`internal/application/service/agent_service.go:944`、`:983`）；但这不是标准部署中绕过沙箱配置/安装的入口。若只希望复用文字指令、不使用技能产品机制，可以另行放进智能体提示词；这是另一种产品接入方式，不属于本次推荐安装路线。

30 个 skill **不需要 30 台常驻沙箱**。它们可以安装到同一沙箱配置的技能快照中，默认由会话按需创建容器并选择允许的技能；技能数量、沙箱配置数量、实际会话实例数量是不同概念。是否需要更多 app 副本或独立后端，应按并发、资源及隔离边界决定，不能按市场条目数量决定（`website-docs/03-features/22-skills-sandbox.md:23`；`website-docs/06-development/04-sandbox-deployment.md:24`、`:43`）。

Lite 本机技能属于桌面客户端的特殊路线；本机 `host` 沙箱目前只支持 macOS，Windows 不能依靠该方式裸跑（`website-docs/03-features/22-skills-sandbox.md:94`、`:96`）。

## 3. MCP 的两类实际阻碍

### 3.1 三个 stdio 模板当前不能直接安装

- `open-meteo-agri-mcp`：`npx -y open-meteo-mcp-server`。
- `qweather-agri-mcp`：`npx -y qweather-mcp`，并要求 `QWEATHER_API_KEY`。
- `amap-farmland-gis-mcp`：`npx -y @amap/amap-maps-mcp-server`，并要求 `AMAP_MAPS_API_KEY`。

原始配置见各目录的 `mcp.json`，如 `marketplace/mcp/qweather-agri-mcp/mcp.json:17`。市场页面会原样把 `transport_type` 和 `stdio_config` 组装成请求（`frontend/src/views/toolbox/custom/marketplaceHelpers.ts:107`），但正式创建请求要求 `url`，只描述 SSE/HTTP（`internal/handler/mcp_service.go:116`、`:118`）；业务层创建/更新、连接管理器及客户端均拒绝 stdio（`internal/application/service/mcp_service.go:39`、`:147`；`internal/mcp/manager.go:104`；`internal/mcp/client.go:275`）。

所以，即使沙箱内有 Node/npm/npx，也不会使这些连接器自动在沙箱运行。建议保持客户端的安全限制，先独立部署经审核、固定版本的服务或 HTTP 适配层，再将模板改成真实 `http-streamable`/`sse` 地址。npm 包是否存在、发布者身份、授权方式、支持字段及服务能力本次没有联网验证，正式部署前必须核验，不能仅凭模板标题判断“官方”或“现成功能”。

### 3.2 十七个 HTTP 模板只预留了连接信息

| 必填信息 | 模板 ID |
| --- | --- |
| URL，无必填密钥 | `nasa-power-agro-mcp`、`soilgrids-isric-mcp`、`faostat-agri-data-mcp`、`china-pesticide-registry-mcp`（密钥可选） |
| URL + API Key | `agromonitoring-mcp`、`caiyun-weather-mcp`、`cnhnb-market-price-mcp`、`plant-id-health-mcp`、`plantnet-id-mcp` |
| URL + Bearer Token | `dji-agri-cloud-mcp`、`gago-remote-sensing-mcp`、`greenhouse-env-iot-mcp`、`leaf-agriculture-mcp`、`sentinel-hub-ndvi-mcp`、`smart-fertigation-iot-mcp`、`topcloud-agri-iot-mcp`、`xag-open-agri-mcp` |

如 NASA 条目明确 `url: ""` 并要求用户填写 MCP 网关地址（`marketplace/mcp/nasa-power-agro-mcp/mcp.json:17`、`:21`）。上游开放 REST API 不等于 MCP Server：需要实现/部署 MCP 协议的工具清单、参数校验、API 转换与认证，再交给 WeKnora。模板的 `X-API-Key` 等头只定义 WeKnora 到网关的认证方式；网关如何取得并使用供应商凭据须另行设计，不能假定两者可直接通用。

连接器添加成功仅创建配置；还需连接并同步 Tools、设置使用说明与工具启停/审批，才能验证智能体调用（`frontend/src/views/toolbox/custom/McpMarketplacePanel.vue:551`；`website-docs/03-features/08-mcp.md:25`）。初次验收只开放读操作；阀门启停、温室控制和农机指令需最小权限、人工审批和审计，不以 `SKILL.md` 中的文字约束代替工具级审批（`marketplace/skills/precision-irrigation-planner/SKILL.md:35`；`website-docs/03-features/08-mcp.md:28`）。

## 4. 本机和仓库部署状态

主代理本次只读检查得到：Windows 已安装 Docker CLI 29.8.2，context 为 `desktop-linux`，但 `docker version` / `docker ps` 报 `dockerDesktopLinuxEngine` 管道不存在，当前 Docker daemon 不可连接。这只说明本机尚未具备可用的 Docker 执行环境，不能推断线上服务器同样不可用。

仓库配置显示：

- `marketplace` 只读挂载已经配置（`docker-compose.yml:59`）。
- app 的 `docker.sock` 挂载仍为注释；Docker 沙箱开关缺省为 false（`docker-compose.yml:63`、`:110`）。系统管理员保存的开关值优先于尚未落库的环境变量回退（`website-docs/06-development/04-sandbox-deployment.md:22`）。
- Compose 的 `sandbox` 服务只是构建/拉取镜像辅助项，`command: ["true"]`、`restart: "no"`，不是需要长期运行的一台通用沙箱。真正的会话容器由 app 按需创建（`docker-compose.yml:424`、`:435`；`website-docs/06-development/04-sandbox-deployment.md:24`）。
- 文档写 Node.js 20，但当前 `Dockerfile.sandbox` 使用 `node:22-slim`，并包含 uv/uvx/pnpm；部署应以目标应用版本对应源码和镜像为准，不直接套用滞后的版本描述（`website-docs/06-development/04-sandbox-deployment.md:9`；`docker/Dockerfile.sandbox:33`、`:59`、`:65`）。

Docker socket 授予 app 控制宿主机 Docker 的能力，需单独接受该信任边界；不要为省事使用 `chmod 666` 或未加密远端 Docker TCP（`website-docs/06-development/04-sandbox-deployment.md:29`、`:35`）。

## 5. 建议的四阶段实施方案

以下是建议，不代表已经执行或获得外部系统变更授权。

### 阶段一：确定部署目标与边界

用户已补充目标为“生物所”部署，可按环境选择单机或多实例；主代理尚未取得目标服务器的远程入口或部署记录，**生物所环境未验证**，本机 Windows 的 Docker 状态不代表该服务器。下一步以只读方式核对目标 OS、CPU/内存/磁盘、应用版本及部署方式、现有副本数、Docker/Redis、出网和访问控制，再确认是否允许 app 控制 Docker及可用模型。仅需命令和文件处理、单台服务器资源足够时先选标准 Docker 沙箱；需要远端隔离、调度或图形桌面时再评估 Cube/E2B。多副本不能让不同 app 各连独立本机 daemon 却假定镜像/容器共享；需统一后端和共享 Redis（`website-docs/06-development/04-sandbox-deployment.md:24`、`:59`）。

用户进一步说明：生物所现有服务是手动拉取镜像部署，并非从本仓库部署；当前已连接 UniVPN。因此仓库 Compose 只能作对照，不能代表线上容器参数。后续应先取得服务器地址、SSH 端口和用户名，核对运行镜像版本/摘要、启动参数与数据卷，保留原部署方式增量接入沙箱；VPN 已连接不等于已经确认目标主机或完成登录，也不授权扫描内网。无需仅为沙箱而重部署数据库或迁移现有知识库。

部署形态需区分应用副本与沙箱节点：30 个技能并不构成增加应用副本的理由。优先做一个沙箱后端节点的小规模试点，再根据同时活跃会话数、实际资源消耗和可用性要求扩展。若现有服务器同时承载重要数据库，或不能接受 app 控制业务宿主机 Docker，则优先评估独立沙箱节点，通过带 TLS 的 daemon 或远端沙箱服务接入，而不是直接挂生产 Docker socket。环境检查不输出完整 `.env`、密码或私钥。

验收：目标主机和版本明确；Docker daemon 或远端后端可连接；可用 `KnowledgeQA`/工具调用模型明确；安全授权范围确定。

### 阶段二：跑通最小沙箱，不安装整批技能

确认目标主机 Docker 服务可用；如尚未安装或未启动，再安排安装或启用。准备与 app 版本匹配的标准 `sandbox` 镜像；按选择挂 socket 或配置带 TLS 的远端 daemon，启用 Docker 后端，在空间创建一个沙箱配置。先采用每会话一台、无图形桌面，以文档默认 CPU/内存/PID/TTL 为起点，并根据资源检查结果设置试点并发，避免挤占现有知识库服务（`website-docs/06-development/04-sandbox-deployment.md:26`）。

验收：完整验证可创建/执行/清理；智能体可读附件、执行一个无外部副作用的小计算、写入输出文件并下载；刷新/下一轮状态保持及取消/超时可用。禁止只看连接 Health 就算完成。

### 阶段三：少量指令型技能端到端验收

先选择 `crop-calendar-planner`、`farming-cost-profit-analyzer` 两个无需第三方实时数据的用例，通过市场注册并安装到该沙箱，等待 ready；为一个智能推理智能体选择相同沙箱、限定这两个技能并绑定可用对话模型。输入完整、可人工核算的测试数据，检查确实读取对应 `skill://.../SKILL.md`，缺失数据有追问、结果不伪造，并在需要时实际运行代码。随后逐批推广其他指令技能，而非同时触发 30 份安装。

验收：市场注册、沙箱 ready、智能体可选、会话实际使用四项一致；测试输入/预期输出可复现。说明型技能不冒充外部软件已安装。

### 阶段四：独立建设 MCP 数据服务，再补计算能力

先从气象只读查询选择一个 MCP 用例：审核实际可部署实现、固定依赖版本、配置服务端凭据，提供受保护的 HTTP MCP 地址，再修正对应市场模板、在 WeKnora 创建连接器并同步工具。不要以安装沙箱代替网关建设，也不要直接把供应商 REST 地址填成 MCP 地址。

验收：MCP 握手与 Tools 同步成功；按明确经纬度查询可核对真实数据、单位与时间；缺失/过期凭据及上游失败可解释。再把它与 `agro-weather-risk-advisor` 组合，最后评估设备控制工具的审批与安全联锁。

后续将 ANOVA、遥感、作物模型等技能升级为真正计算型包时，补 `scripts/`、固定版本依赖、样例输入、预期结果和自动化测试；标准镜像只提供基础运行时，不自动包含统计、GIS、生物信息学或作物模型全套依赖。先验证一个 CSV→真实计算→可下载结果闭环，再扩展专用环境。
