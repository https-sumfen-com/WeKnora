# 生物所 WeKnora 沙箱现网核实与实施方案

## 最新状态：个人安装版（2026-12-08）

个人安装版已发布：app `2026.12.08.3`、frontend `2026.12.08.3`、sandbox `2026.12.08.3`，数据库 137（dirty=false）。平台只提供沙箱能力，不再给用户自动安装技能；市场技能、连接器按认证个人账户安装，运行、文件、授权隔离。原 Docker、WebODM 与 docreader 未修改。

17:56 北京时间补充：仅前端修复旧受管安装入口和聊天 `@` 的继承判断，已发布并通过真实浏览器验收。农事日历、成本分析个人安装均 201；旧链接自动进入个人市场，三项个人技能可在 `@` 菜单选择。后端/数据库/沙箱及模型、智能体配置未修改，独立前端 canary 已 Stop。公网 `/platform/toolbox/skills` 与 `/platform/creatChat` 均返回本次构建；根路径代理与模型执行/下载仍为独立待办。

完整回归、真实容器执行及 CSV 读取通过，具体证据与限制见 [个人安装验收记录](../../specs/user-installed-marketplace/validation.md)。公网 API 正常，但公网首页当前 502，尚待确认 `120.78.235.152` 的入口转发配置；用户网页登录下载也待手测。下方早期“默认给所有用户启用两项技能”的方案已被个人自主安装需求取代，不应继续按旧方案实施。

归档补充：用户于北京时间 16:34–16:39 点击旧“安装到沙箱”入口，旧空间接口返回 403，个人安装记录为 0；不是成功安装。后续需修正入口引导并从 `/platform/toolbox/skills` 使用“安装到我的账户”。早期 `publish-platform-sandbox.py` / `weknora-sandbox-rollout.py` 保留为历史过程记录，禁止直接重放其默认技能发布或旧二进制回退操作；个人安装版以新发布脚本、所有者保护和上述验收记录为准。

## 2026-12-08 发布结果（13:54–13:57，页面业务验收待完成）

已发布不带 `-sono` 后缀的正式服务，原 `docreader`、SN550-10 的 Docker/WebODM 和其他 Job 未修改。

| 组件 | 发布镜像标签 | 固定 digest | 正式 allocation |
| --- | --- | --- | --- |
| app | `weknora-app:2026.12.08.2` | `sha256:86674544d041dbed01c6e53fdd575d02b51e5d944312f45100d025354ced6aed` | `51eae33f-ba02-3d27-f1ef-cfc85eb7622c` |
| frontend | `weknora-ui:2026.12.08.1` | `sha256:57445088fdcb9443594f85aa29e2ce3b64b626836837b59defe39d2fe122be15` | `8774782e-16de-5ade-775c-5699456f45b6` |
| sandbox | `weknora-sandbox:2026.12.08.2` | `sha256:10d0e8b078986397092354e1ef9522bc6820b20060c350aa3e2efb0d22512991` | 按用户会话按需创建 |

镜像仓库前缀均为 `172.16.1.122/weknora/`。正式 app/UI 均 `running`、`healthy=true`、0 次重启，Consul 各 1 个 passing；8080 健康接口、18080 首页及首页引用的 14 个静态资源为 HTTP 200。docreader allocation `fea3b8e8` 与原镜像保持不变。

发布经过独立的 `weknora-app-platform-canary:18081`。预发布发现 gojieba 编译期 `/root/go` 与现网镜像 `/go` 词典路径不同，已在 app `.2` 镜像设置 `JIEBA_DICT_DIR` 后验证启动；未让故障镜像承接生产。保留原 AnyDoc 编译标签及 Debian/GCC ABI。确认正式健康、Redis PING 正常、live-run 标记为 0 后，以仅 WeKnora 前端容器内 Nginx graceful reload 过渡流量，再更新正式 Job。新前端已恢复正式 Consul 上游；临时 canary 已 Stop，未 Purge 正式 Job。

平台头配置已通过受控运维事务初次注册到 tenant 0，仅包含两个已核对 SHA256 的纯指令技能。没有修改任何用户权限、创建 API Key 或提取浏览器令牌。普通用户配置按空间不可变复制、按会话独立容器；显式禁用/自定义配置仍优先。未认证访问平台配置与空间配置均为 HTTP 401。单会话 2 CPU / 2 GiB / 512 PIDs，平台总 6 个、每 Web 用户 2 个，900 秒空闲回收；无外网、主机挂载或共享环境凭据，临时工作目录不承诺重启后保留，正式产物沿用会话文件存储。

SN550-10 的 6 个原 WebODM 容器均运行，StartedAt / RestartCount 与部署前一致；原 Docker PID=1590、context=`default`、daemon.json 哈希未变，WebODM 8000 返回 200。仅新增的 Rootless 服务保持 active。已删除两台主机上本次临时证书传输包，运行证书未删除。客户端/服务端证书在 **2027-03-08 12:05（北京时间）** 到期，需提前续期；CA 到期为 2027-12-08。

回退文件位于 SR850 私有目录 `/home/dev/weknora-sandbox-ops/20261208-rootless/` 的 `weknora-app.pre-rollout.json`、`weknora-frontend.pre-rollout.json`，旧镜像标签均 `2026.12.2.1`。只读回退调度 Plan 无 placement failure，**未实际回滚生产验证**。回退时先排空会话，以当前 JobModifyIndex 防并发覆盖，仅恢复这两个目标 Job；平台头和既有会话绑定不应批量删除。原 Job JSON 含环境变量，禁止复制进仓库或聊天。操作辅助脚本见 `scripts/sws/weknora-sandbox-rollout.py`、`publish-platform-sandbox.py`、`count-live-runs.py`。

**尚未完成：**生产模型通过页面调用两个技能及实际下载产物、普通用户受管卡片只读体验。已有两空间三容器的真实 Docker 集成测试与计算/文件读取证据，不等同于生产模型对话验收。当前 Chrome 窗口操作无法可靠切到 WeKnora，已请用户将已登录页面恢复到前台；未提权或绕过认证完成此项。

## 2026-12-08 实施进度（截至 13:16，尚未切换生产）

- 已在 SN550-10 新建禁止登录的独立账号 `weknora-sandbox`（UID 1001），Rootless Docker 29.3.1 独立数据目录 `/data/weknora-rootless`，未修改原 Docker 配置或 context。专属账号实际启用 cgroup v2 的 CPU、内存、PIDs 委派，总上限 8 CPU / 16 GiB / 4096 tasks。
- 已启用 mTLS 2376，未提供客户端证书会被拒绝；SR850 到新沙箱的 mTLS `_ping` 已通过。证书和密钥只保存在服务器受保护目录，未写入仓库。
- 已构建首批两个纯指令技能镜像 `weknora-sandbox:2026.12.08.2`。双容器强化测试已验证独立文件/环境、无网络/主机挂载、实际 cgroup 配额、只读根文件系统、有界 tmpfs；A 写满临时目录或被停止时 B 不受影响。
- 已实现平台发布、按空间生成不可变受管配置、会话独立绑定、普通用户免配置、只读权限和受保护 TLS 凭据目录。平台创建使用 Redis 分布式准入，平台最多 6 个、每 Web 用户最多 2 个沙箱，满额明确返回错误，不取消已有任务。
- 真实 Docker 集成验收已通过：两个空间、同空间不同用户共 3 个独立容器，农事日历与成本示例计算、文件产物读取、A 取消后 B 继续运行。该验收尚不等同于生产智能体的真实模型对话验收。
- 前端类型检查、生产构建与默认技能资源测试已通过。后端回归保留一个既有例外：用户原有 `config/builtin_agents.yaml` 指定了 `builtin-rerank-default`，而旧用例 `TestWeKnoraAssistantTakesWorkspaceRerankModel` 要求此字段为空，未覆盖用户配置。
- 正在用现网相同 Debian 12 / GCC 12 环境构建发布包，并保留已核实的 `anydoc` 编译标签。尚未修改生产 Job、注册平台默认配置或切换生产流量。下方早期快照保留为过程记录，以本节及后续验收记录为准。

## 2026-12-08 最新需求：平台统一默认，用户免配置

用户在同意 Rootless 方案后进一步明确：希望与平台内置模型、智能体类似，由平台管理员配置一次沙箱及首批技能，其他用户进入后直接使用，而不是每个工作区自行安装、配置和绑定。此需求超出当前“命名沙箱属于空间、智能体显式绑定”的现成能力，需先设计并实现平台默认与继承机制，不能通过将同一个空间配置 ID 硬填到所有空间或共享单个会话容器来替代。

建议目标：平台维护默认运行后端和技能集合；没有显式空间配置时继承平台默认；空间/智能体有配置时按权限覆盖，显式禁用优先；会话运行目录、文件、凭据和权限仍按空间与用户隔离。首批技能为 `crop-calendar-planner`、`farming-cost-profit-analyzer`，普通用户无需理解沙箱或手动安装。必须另行核对平台默认智能体的继承、技能快照归属、现有会话绑定、迁移和回退，再发布代码，不直接批量改写生产租户配置。

截至这一需求澄清时的实际进度：

- 已在 SR850 的 `/home/dev/weknora-sandbox-ops/20261208-rootless/` 以受保护文件保存三个 WeKnora Job 的回退配置，未修改 Job。
- 已在 SN550-10 同名私有操作目录保存 6 个现有容器的 ID、启动时间、重启次数、原 Docker 主进程 PID、daemon 配置哈希和默认 context 基线。
- 已仅新增 `uidmap=1:4.8.1-2ubuntu2.3`、`slirp4netns=1.0.1-2`、`libslirp0=4.6.1-1ubuntu0.2` 三个依赖包，0 个已有包升级、0 个移除；使用 `NEEDRESTART_MODE=l`，未执行输出中的服务重启建议。
- 已从 Docker 官方 HTTPS 下载并传入固定版本 `docker-rootless-extras-29.3.1.tgz`，本机与 SN550-10 校验值一致：`63da589dc7fbbe252bbd70265f576a12c3372bbc47d8d21bcffd0ff7994fcce5`。尚未解压、启动 Rootless daemon、生成证书或创建沙箱。
- 当前用户级 cgroup 可用控制器仅 `memory pids`，CPU 委派仍待解决；未重启 `user@1000.service`。执行过无需重启的属性设置探测，但控制器列表没有变化，不能宣称 CPU 限制已就绪。
- 当前浏览器账号 `sumfen` 的默认空间是 `sumfen's Workspace`（10000），角色为 Owner，但 `is_system_admin=false`。空间 Owner 不等于系统管理员；未提升账号权限或绕过认证。
- 两个技能尚未安装或完成验收。由于需求改为全平台默认，不先落地仅当前空间可用的临时绑定方案。

## 2026-12-08 实施前复核：原候选并非专用机

用户已授权按方案开始，先检查 SN550-10，确认无问题后部署，并要求不影响现有 WeKnora 和其他服务。11:38–11:46 经实时 Nomad/Consul 和用户确认账号后的 SSH 检查，发现原先仅依据 Nomad 的候选判断不充分：**SN550-10 无 Nomad 运行 allocation，但有 6 个长期运行的非 Nomad Docker 容器。** 因此不能把它当作已经专用、可以重启 Docker 或开放现有 daemon 的沙箱节点。

| 运行容器 | 镜像 | 现状 |
| --- | --- | --- |
| `webapp` | `sf-work/webodm_webapp:0.1.0` | Up 4 weeks，8000 端口 |
| `worker` | `sf-work/webodm_webapp:0.1.0` | Up 4 weeks |
| `node-odx-1` | `sf-work/nodeodx:0.1.3` | Up 4 weeks，3200 端口 |
| `clusterodx` | `sf-work/webodm_clusterodx:0.1.0` | Up 4 weeks，3100/8800/10000 端口 |
| `db` | `sf-work/webodm_db:0.1.0` | Up 4 weeks |
| `broker` | `sf-work/redis:7.0.10` | Up 4 weeks，6379 端口 |

Docker 29.3.1 的实际数据目录为 `/var/lib/docker`（根盘约 219 GiB 可用）；`/data` 为另一块约 20 TiB 文件系统，约 17 TiB 可用。六个容器采样资源占用较低，但低占用不等于没有业务，不能停止、清理或迁移它们。

检查了同机隔离的备选路线：系统已有 cgroup v2、用户级 systemd 和 dev 的 subordinate UID/GID 范围，但尚无 rootlesskit、newuidmap/newgidmap、slirp4netns 或 rootless Docker 启动脚本。可进一步设计独立 Rootless Docker 运行时，采用独立数据目录、socket、TLS 端口和资源限制，保留现有 rootful Docker 与 CLI 默认 context；这与原“专用节点”前提不同，需先确认共享主机上的运行边界，再安装依赖和落地。不能把现有业务 daemon 的 socket 简单代理出去作为替代。

本轮停在部署前检查：未安装包/镜像、未新增或修改服务、未更改防火墙/daemon/Nomad 配置、未创建沙箱、未安装两个技能。SSH 首次连接按用户确认的目标采用新主机密钥首次信任并写入本机 known_hosts；未关闭已知主机密钥变更校验。

收尾复核：WeKnora 三个正式服务 Consul 各 1 个 passing 实例，app `/health` 与前端首页均为 HTTP 200；原 allocation 和镜像未变。后续旧章节中的 SN550-10 “独立节点候选”必须结合本节，不再视为可直接部署的已验证专用机。

Rootless 设计依据：[Docker Rootless mode](https://docs.docker.com/engine/security/rootless/)、[Rootless TCP 接入及资源限制](https://docs.docker.com/engine/security/rootless/tips/)。未执行这些文档中停止既有 rootful Docker 的示例命令。

## 范围与采集时间

采集时间：2026-12-08 11:23–11:30（Asia/Shanghai）。目标是 `sws-core-ha` 中不带 `-sono` 后缀的 WeKnora 服务。按 `sws-server-ops` 使用 Nomad/Consul 只读 API，并经已确认的 `dev@172.16.1.122` SSH 检查 Docker；数据库查询强制 `default_transaction_read_only=on`，仅取功能配置与数量。未安装镜像、创建沙箱、修改 Job/变量、重启服务或执行数据库写操作。本文不包含凭据或完整环境文件。

## 现网结果

| Job | 节点 | 运行镜像 | Allocation（前缀） | Nomad / Consul |
| --- | --- | --- | --- | --- |
| `weknora-app` | SR850 / 172.16.1.122 | `172.16.1.122/weknora/weknora-app:2026.12.2.1` | `d4a3e204` | running、healthy / passing |
| `weknora-frontend` | SR850 / 172.16.1.122 | `172.16.1.122/weknora/weknora-ui:2026.12.2.1` | `60515810` | running、healthy / passing |
| `weknora-docreader` | SR850 / 172.16.1.122 | `172.16.1.122/weknora/weknora-docreader:2026.11.12.1` | `fea3b8e8` | running、healthy / passing |

三个 Job 均为 count=1、固定在 SR850，任务重启次数均为 0。另有一套 `-sono` 服务在 SN550-14，其 app 镜像为 `1.1.6`，不是这套服务的同版本副本，本次不调整。

应用层验证：

- `http://172.16.1.122:8080/health`：HTTP 200，`{"status":"ok"}`。
- `http://172.16.1.122:18080/`：HTTP 200，页面标题 SONO。
- 受保护的沙箱配置接口返回 401；未尝试绕过登录，因此尚未完成管理员界面、模型工具调用、沙箱创建和技能执行的应用层验收。
- Redis `172.16.1.122:6379` 的 Consul TCP 与 PING 检查 passing；MinIO 检查 passing。PostgreSQL 当前 passing 主库仍为 SN550-6（172.16.1.128）。

这些健康检查不等于已验证全部业务功能。docreader 标签与 app 不同，本身不能证明不兼容，也不构成本次顺带升级理由。

### 镜像与运行条件

- app 镜像创建于 2026-12-02，其运行镜像 ID 为 `sha256:afee1c02527f5671af7b39dd4edf178285c1fad3fb8d2982a09db7ede875f7bb`；没有可核对源码提交的 OCI 构建标签，不能仅凭标签假定与当前工作区完全一致。
- SR850 已安装 Docker 29.3.1，96 个逻辑 CPU，Docker 数据目录 `/data/docker-registry`，无需重新安装 Docker。
- 宿主机 Docker socket 存在，模式 0660；app 容器没有挂载该 socket，容器内部检查也确认不存在 `/var/run/docker.sock`。
- app 实际进程为 root；直接挂载生产宿主机 socket 将赋予它控制该宿主机全部 Docker 工作负载的能力。
- SR850 没有发现名称包含 sandbox 的本地镜像，也没有运行沙箱容器。远端节点或其他仓库是否已有可复用镜像，本次未核实。
- Job 保存了旧式 `WEKNORA_SANDBOX_MODE=docker`、`WEKNORA_SANDBOX_DOCKER_IMAGE=wechatopenai/weknora-sandbox:latest`、`WEKNORA_SANDBOX_TIMEOUT=60`。当前源码不以这些变量代替命名沙箱配置；当前启用开关是 `WEKNORA_SANDBOX_DOCKER_ENABLED` / `sandbox.docker_enabled`（`internal/sandbox/docker_enabled.go:11`）。
- 运行容器没有 `WEKNORA_SANDBOX_DOCKER_ENABLED` 或 `DOCKER_HOST`；数据库没有 `sandbox.docker_enabled` 设置行。按当前源码规则，尚未设置的 Docker 后端回退为关闭，执行前仍应核对运行版本。

### 市场与数据库状态

- `/data/weknora/marketplace` 已挂到 `/app/marketplace`，现网同样有 30 个 skill 目录与 20 个 MCP 模板，数量与本地一致；未逐文件校验哈希。
- 当前 marketplace 挂载可写；它只承担分发，后续建议在核对写入需求后改为只读，不把该调整混入未授权操作。
- `/app/skills/preloaded` 另有 4 个预置技能目录，不能将其视为这 30 个市场技能已安装。
- 数据库存在 `tenant_sandbox_configs`、`tenant_skills`、`tenant_skill_catalog` 等功能表；有效沙箱配置 0、技能安装记录 0、技能目录记录 1、空间禁用脚本策略记录 0。这是该 app 所连数据库的汇总，不代表其他数据库。
- 模型表有 2 个 active KnowledgeQA 模型；状态 active 不能证明供应商接口和工具调用实际正常，需在正式安装前验证。

市场自身的兼容性问题不变：30 个技能目前是无脚本的领域指令包；17 个 HTTP MCP 需要真实地址；3 个 stdio MCP 被当前创建和连接代码拒绝。详情见 [市场审查](marketplace-sandbox-readiness.md)。

## 资源比较与部署决定

以下是实时 Nomad client stats，非只看调度预留，也非长期峰值容量承诺。

| 节点 | CPU | 总内存 / 当时可用 | `/data` 可用 / 使用率 | 判断 |
| --- | --- | --- | --- | --- |
| SR850 | 96 逻辑 CPU | 1007.4 / 975.0 GiB | 4.10 TiB / 59.0% | 足以试点，但同时承载 Harbor、MinIO、Redis、WeKnora 和其他 Docker 业务 |
| SN550-10 / 172.16.1.132 | 48 逻辑 CPU | 471.9 / 460.6 GiB | 16.77 TiB / 11.4% | 当时 Nomad 运行 allocation 为 0，优先作为独立沙箱节点候选 |

**建议保留现有 WeKnora 应用单实例，新增一个独立的 Docker 沙箱后端节点；优先评估 SN550-10，而非初期扩成多应用副本或直接建设 Cube/E2B 集群。** 当前技能不需要图形桌面，尚无证据需要 GPU 或多节点沙箱调度。

SN550-10 仍为 eligible 节点，0 allocation 不等于长期专用或没有非 Nomad 业务。正式选定前须核对该机的用途、实际 Docker 工作负载、Docker 数据目录和维护计划，并通过集群配置预留/隔离沙箱资源。若该机不允许专用，再评估 SR850 的受控小规模试点，而不是直接授权控制生产 Docker。

## 实施顺序与验收

### 1. 固定版本并备份回退材料

核对当前 app/前端是否支持文档中的配置和安装接口；从当前 Nomad Job/对应模板保存旧镜像、非敏感变更清单和受保护的完整回退配置。不得把 Job 中的密码或 Token 写入仓库。准备与应用版本验证兼容的标准 sandbox 镜像，以固定标签/摘要发布到现有 Harbor 的约定项目，不继续依赖漂移的 latest。

### 2. 接入独立 Docker 后端

确认 SN550-10 后，将其 Docker API 通过双向 TLS 提供给 app，配置 `tcp://172.16.1.132:2376` 及应用可读的证书目录，防火墙仅允许必要来源。不得开放未认证的 2375，也不把 daemon 凭据放进 URL 或市场包。此步骤需要主机和 Nomad 配置变更，当前尚未执行。

在 SR850 的 app Job 中挂载必要的只读证书文件；启用当前版本支持的 Docker 后端开关。frontend/docreader 不需要因此获得 Docker 权限。随后用管理员身份在空间创建一个命名 Docker 沙箱配置，选择固定镜像、每会话一台、bridge 网络、无桌面。

文档默认 2 CPU / 2 GiB / 512 PID、空闲 TTL 1800 秒可作为轻量试点起点；统计/GIS/生信任务按实际测试再调整。先人工控制到 1–2 个并行会话，并限制出网范围与凭据权限。

**Nomad 边界：**Docker 后端的会话容器由 WeKnora 直接通过 Engine API 创建，不自动成为 Nomad allocation。不要新增一台常驻 `weknora-sandbox` Job 并误以为完成接入；app 的 Nomad 资源预留也不会替这些容器记账。独立节点仍需容量预留、容器资源限制、磁盘监控和 TTL 清理（`website-docs/06-development/04-sandbox-deployment.md:24`、`:39`；`docker-compose.yml:424`）。

验收：完整验证可以创建、执行命令并销毁临时沙箱；只看 Docker 连接或健康检查不算通过。

### 3. 首批技能与智能体验收

先安装 `crop-calendar-planner` 和 `farming-cost-profit-analyzer`，等待实际安装状态 ready；为一个智能推理智能体选择相同沙箱配置、可用模型和这两个技能。验证说明加载、缺失数据追问、实际小计算、附件读取、输出文件下载、下一轮状态保持及超时取消。

通过后逐批安装其余技能。30 个技能可以共用配置快照，不需要 30 台常驻沙箱；有说明不等于具备 ANOVA/GIS/作物模型软件，计算型任务要另补脚本、依赖和可复现样例。

### 4. MCP 独立接入

先建设一个只读气象 HTTP MCP 服务并验证，再填写市场地址、同步工具、组合天气分析技能。不要将普通天气 REST 地址直接当作 MCP 地址，也不要为了运行三份 stdio 模板解除后端安全限制。设备控制工具另设最小权限、人工审批与审计，初期不开放真实控制动作。

## 未核实项与现网风险

- SN550-10 主机级 Docker 工作负载、数据目录、专用许可和 TLS 接入尚未检查或配置。
- 当前管理员身份下的沙箱/技能界面、模型实际调用、sandbox 镜像构建与出网、本批技能运行均未验收。
- Nomad 当前只有 2 个 Server peer（172.16.1.124、172.16.1.125），SN550-1 仍缺失；12 个 Client 均 ready。控制面冗余不足，不能宣称完整 HA，也不应在本次沙箱任务中顺带重启控制节点。
- PostgreSQL HA Job 的 allocation deployment healthy 标记为 false，但 Consul 有 passing 主库且本次只读查询成功；不能据此判定数据库不可用。本次不修复或升级该集群。

数据来源：Nomad `/v1/status/{leader,peers}`、`/v1/nodes`、`/v1/job/<id>`、`/v1/job/<id>/allocations`、`/v1/client/stats?node_id=...`；Consul `/v1/health/service/<name>`；SR850 上经 SSH 的 Docker inspect/ps/image ls、文件目录计数和只读 SQL；应用健康与首页 GET。原始含敏感字段的 Job、环境变量及数据库配置未落盘。
