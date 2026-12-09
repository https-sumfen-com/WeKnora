# 开发与验证记录

状态：2026-12-09 已完成全平台能力开放、临时市场包/智能体清理与最终普通账号复核，其他 17 个 Nomad Job 配置版本不变。正式完整包安装、依赖/参考文件/断网运行、真实模型工具、API 和无头浏览器下载/@ 验收通过；卸载和最终重启后的历史下载也已通过。公网根路径的历史代理故障保留，登录路径及新版本资源正常，详见 [发布记录](release-20261209.md)。下文保留历史失败和修正，不将其误读为最新状态。

## 2026-12-09 全平台开放与最终复核

- UniVPN 恢复后重新读取现网：app=420553、UI=420624、docreader=376101，均 Consul passing；主进程 UID1000，私有目录 UID1000/0700，迁移 138 clean。Redis live-run、Asynq active、非终态个人构建和全局构建租约均为 0；原全量备份仍在 6 小时门禁内。
- 精确卸载本次临时技能，文件/版本权限撤销，聊天 picker 不再出现；仅撤下哈希与备份一致的临时 ZIP/sidecar、删除该账号本次临时智能体。原安装、会话及历史产物保留。production-business-proof 的全部门禁均为 true。
- `open-plan` 通过；额外逐项比较确认差异只有 `WEKNORA_PERSONAL_SKILL_INSTALL_ACCOUNTS` 从验收账户变为空，未改镜像、网络、资源或其他 Job。CAS 420553→420674，最终 allocation `7adca614-2c1e-0461-366f-a86913733919`，Nomad deployment successful、Consul passing、迁移 138 clean。
- 16:55:01（北京时间）只读最终检查通过，证据位于服务器 root-only `post-open-health-20261209.json`；可复核脚本 `scripts/sws/personal-bundle-final-check.py`。三项功能开关为 true，安装白名单为空；个人安装行数与开放前相同，未自动授予技能。其他 17 个 Job index 不变，docreader 仍为 376101；平台共享镜像、session 分配和 network=none 不变。
- 提供的普通账号正常重新登录，管理员接口仍 403，invite_only 未改。两份历史产物在卸载/重启后重新鉴权下载及 SHA-256 校验成功，匿名仍 401。随后独立 headless 再次正常表单登录、真实点击下载并核对文件名/内容/hash，通过 history 模式，退出 0、pageerror=0。证据 `production-ui-history-post-open-20261209/proof.json`，不再错误期待已撤销临时技能仍能 @。
- 正式环境 JWT 配置确实命中源码拒绝的示例值，运行时按进程随机回退，因此维护重启会使旧 Token 失效。仅通过正常登录刷新验收会话，没有擅自轮换密钥；固定认证密钥属于另行受控配置事项。
- 公网 `/` 连续两次 502；相同症状已记录于 12 月 8 日提交 c9da05726 的 user-installed-marketplace/validation.md，非本次新增。服务器解析到 120.78.235.152，当前 SR850 Nginx 无对应域名配置；内部相同 Host/转发头的所有路径 200，公网 `/index.html`、`/login-back`、主 JS 均 200，新 HTML 哈希正确。没有修改未知公网代理，未宣称整站首页故障已修复。
- SN550-10 原 rootful Docker 仍自 2026-11-08 运行，WebODM 六个容器 Up 4 weeks，uavproinst 未操作。Rootless 所属 user@1001.service 仍为 8 CPU / 16 GiB / 4096 Tasks，不以父 slice 无限额误判实际服务限额。
- 正式复核完成后，按私有 state 中的精确 ID、归属标签、独立 DB/Redis 地址核验五个 canary 容器；确认无构建任务、租约、live-run 或活动队列后，仅停止本次 app/UI/mock/Redis/PG，不删除容器、卷、网络或审计。其余运行容器保持 running，SDK 已停止。停止前探针首次使用默认 psql socket 而失败，未执行任何 stop；按原创建脚本的真实 `/tmp` socket 与 PG18 客户端重验后才停止。
- canary 停止后再次确认正式 app running、RestartCount=0，最近 10 分钟 panic 和个人构建 error 计数均为 0；内部 health 与公网 login-back 均 HTTP 200。rootful Docker 启动时间、六个 WebODM 容器运行时长保持不变，未触碰 uavproinst。

## 正式发布最新记录（小范围已通过，全平台开放待网络恢复）

本节为此前阶段快照，已由上节覆盖；保留断网期间的真实状态与故障经过。

- 核心提交 `ef7fa4fbdb337c5f88f4d9d5a4b2d6a516e58ad5`，122 个文件。未提交无关 `config/builtin_agents.yaml.old.261113`。57 个后端/依赖桥接/迁移源文件与独立验收环境逐项 SHA-256（UTF-8 LF）一致，清单见 release-source-manifest.json。
- Harbor 使用部署账号已有 Docker 认证，未复制密码到沙箱；新 app digest `e3dcf16561821bc840df92f8f5cefbd4261e52d6f6c90a65d9ff388727e9a7b7`、UI `e67e731facac27e3af7da3d069622e55ba659d00af44d55b6fa435c07648a5e4`，均已按不可变 digest 拉取到 SR850。
- PG18 低资源全量导出完成，6,185,979,207 字节，SHA-256 `b5515871c74b1cf332a4c1daa4c7c66258f55c55bf93cc21bfffc3144ff3e1e7`。先前验证脚本误用了 Path.open(opener=...)，修为 built-in open 并补实际 0600/排他创建回归；对已完成文件重做 TOC 与**全部数据块解码**，退出 0。并非仅检查头部或 TOC。有效备份和原 Job/环境只存服务器 root-only 运维目录，未入 Git；未恢复数据到生产。
- 正式 invite_only 实际不开放新用户注册，邀请链接仅供已有用户加入。用户提供的账号正常登录成功但非系统管理员，没有提权或改注册策略。改用该普通账号进行正式最小权限验收；双账户隔离已在独立 A/B 环境通过，未伪称正式环境创建了两个账号。
- app 通过 JobModifyIndex=418902 CAS 注册为 420553；首次启动因新目录 root:root/0700 与入口 gosu 后的实际 UID1000 不匹配而失败，已明确报告。真实 UID1000 bind-mount 探针先退出 1；只将本次新建且为空的私有目录改为 1000:1000，保持 0700，探针转为 0。未递归 chmod/chown 配置目录，不改 image、socket、TLS 或其他服务。修正后同一镜像自然重调度恢复，未执行旧版回滚、Stop/Purge 或强制重调度；预检已改为检查 /proc/1/status，而不是 Config.User/docker exec id。
- app 最终 allocation `bf14a611-ca1f-bbf9-312b-787ecbcacaee`；UI CAS 419047→420624，allocation `274d8614-3fda-18af-f599-b447d0cb7e3d`。两者 Nomad deployment successful、Consul passing，app HTTP 200、PG138 clean。docreader 最后已知 JobModifyIndex 376101 未变，Consul passing。切换与修复均仅作用于 WeKnora app/UI 和本功能新私有目录。
- 临时发布明确标注的市场 ZIP `weknora-bundle-release-check-20261209`，没有个人上传，也没有改已有市场条目。安装白名单仅含授权普通账号。正式 headless 正常表单登录、键盘点击“安装到我的账户”取得 202（非 403），观察非 ready→可使用与本人 CSV 预览，退出 0，证据 production-ui-install-ef7fa4fbd/proof.json。安装任务 `198afd66-7078-45ed-a8bd-883820ed7be1`，版本 `f665d74f-17e8-4a23-a8df-43c16599d957`。
- 正式现有模型实际调用 shell_exec，Python six 1.17.0 / npm ms 2.1.3 在私有目录导入；Python/Node 均 UID1000，参考 CSV/模板读取正确，公网、内网、元数据、代理回环连接失败；生成带新 nonce 的两份新消息产物。真实工具 stdout 标记、exit 0、鉴权 HTTP 文件名/字节/SHA-256 均验证，匿名 401。不是仅 ready 状态或协议模型桩。
- 正式 headless 再次通过正常密码表单登录，实际点击下载两份新 CSV/TXT，核对文件名、内容与哈希，再从产物进入本次会话，@ 列表出现已安装临时技能。production-ui-downloads-ef7fa4fbd/proof.json 退出 0。未读取用户浏览器 profile 或控制鼠标，未将密码写入代码/日志/凭据文件。
- 维护后先前有效期未结束的旧 Token 返回 401，验收按正常重新登录继续；未擅自更改认证密钥。源码存在示例 JWT 配置时的按进程随机密钥回退，正式具体环境值仍需网络恢复后做不泄密复核。
- 浏览器最终 PASS 后所有内网 SSH 同时中断，Nomad 超时，重试 SSH 在认证前关闭。已请求恢复 UniVPN。当前仅验收账户可安装新完整包；临时 ZIP/sidecar、账户内临时技能及临时智能体仍待精确清理，尚未执行 open。最终原服务对照和全平台开放仍不可勾选。

## 2026-12-09 最终故障矩阵和发布预检

- `personal-skill-fault-check.py` 的 versions/failed/cancel/restart/uninstall 均记录通过，使用独立 canary 的真实 JWT、PG18、Redis、Rootless Docker 和 HTTP 鉴权下载；协议模型仅用于固定工具调用，不代表真实模型推理或农业结论质量。
- A v1 快照不随私有市场改为 v2 而变化；普通 B 自建模型/智能体、安装并运行 v2。A 主动升级后旧 second 会话仍输出 v1，新 upgrade 会话输出 v2。A 即使为测试系统管理员，猜 B 任务/版本仍是 404。
- 不存在的 Python 依赖使升级明确失败，有限重试到 attempts=2，A 原 v2 仍 active，B 新 nonce 运行和下载继续成功。首轮 fixture 被 umask 077 创建为 app UID 不可读的 0600，HTTP 400 正确拒绝；调整本次发布样例为 0644 后才进入真实构建。另一次探针错误期待 retry=200，实际接口为设计中的 202；没有改产品接口来迎合测试。
- Node 有限 postinstall 在真实 offline 容器写入等待哨兵后取消；B 越权取消 404，A 取消成功，task-scoped 容器消失且 PG task/global lease 都释放。另一任务进入相同离线阶段后只 KILL/start 精确私有 app CID，构建容器起初仍存活；重启 reaper 最终置 build_interrupted、清理容器并释放租约，A 成功版本和 B 均不变。
- 卸载 A 的 Bash 后本人版本文件接口 404、旧/新对话 @ 列表不再含该技能；历史产物 HTTP 下载内容/SHA-256 仍一致，B 越权下载 404，B 安装和真实运行不变。只按精确标签回收已完成的自建测试会话缓存，逻辑会话、pin、历史产物均保留。
- TTL 补强探针曾出现原容器已被回收而执行在新容器成功的情况，不能以此宣称旧 CID 存活。UID1000 的真实 touch 与 utime(now) 均成功，排除权限假设。加入实际 marker 时间断言、Docker 事件投影和另一账户重连后，连续 3 轮通过；此前人为回溯标记在旧进程仍可 sweep 时存在故障注入时序歧义。探针随后调整为先停止本私有 app 再注入过期标记；不改变生产 TTL 或共享 daemon，不能承诺已空闲过期容器永不回收。
- `headless-ui-final-v58` 退出 0：独立 headless Chrome 登录、本人 CSV 参考文件预览、CSV 和 jsmin JS 产物真实点击下载/文件名/字节/hash、聊天 @ 四个剩余技能通过，卸载的 Bash 不再出现；无 pageerror，不读取现有 profile、不控制鼠标。
- 五个前端测试文件再次 23/23 通过、vue-tsc 退出 0；保留原 Vue expose 警告。最终生产构建和服务端全回归进行中，新增真实 PG 物理 GC 测试尚未通过，不据此放行。
- SR850 只读预检：app JobModifyIndex=418902、UI=419047，镜像仍分别为 9df488.../602a17...；docreader 和二者 Consul 均 passing。PG18.2、迁移 137 clean、同账户规范技能名无重复；知识处理、Redis live-run 和 Asynq active 均为 0。持久化配置目录位于本机 XFS，约 4 TiB 可用；未把本地锁当成 NFS 验证。
- 发现旧 app 内 pg_dump 是 15.19，不能用于 PG18 完整备份；发布前须用匹配 PG18 工具做受限备份，不能跳过或降级数据库。新发布脚本目前只有 preflight/prepare，不包含生产切换动作，未推送镜像、执行生产迁移或更新 Nomad Job。

### 最终回归结果

- 最终服务端命令 `CGO_ENABLED=1 GOMAXPROCS=2 GOPROXY=off go test -p=1 -tags anydoc ./internal/... ./cmd/server` 在独立 SDK 中退出 0（server-final-v59.log）。覆盖服务端，不包含未缓存桌面依赖的 cmd/desktop，不能称为 `go test ./...` 全平台通过。
- 新增 PG 物理 GC 测试首轮因测试回调函数参数类型不匹配编译失败，修正为 context.Context 适配闭包后重跑完整服务端。真实独立 PG18 再跑迁移、并发认领、降级拒绝及 COMMIT/ROLLBACK 等待通过；`physical-gc-uses-real-postgres-retention` 实际删除仅一个无引用源，保留 live grant、pin、queued task 与 cleanup lease 的其他四个私有源。写入墓碑并保留账户目录；未操作生产数据。
- 前端最终构建退出 0，6978 modules，原 large-chunk 警告不影响成功；index.html SHA-256 `4927d299f3ec7e397244b0848553506bd7cd0f61611b962c8510caea19dc4cf0` 与当前已验收 canary UI 实际文件一致。
- 发布私有目录与新个人存储目录已经建立，均 root-only 0700，实际跨进程 flock 竞争通过。只创建并移除了本次唯一锁探针文件，未改既有配置文件。未更新生产 Job。
- 首次 PG18 备份 helper 因没有现有 app 的 Consul DNS 而连接失败，保留空 dump 与私有 stderr；临时凭据已移除。改为仅该 helper 使用 app 相同的 DNS，不改主机/daemon。重试进行中，备份未验证前不发布。
- Rootless 用户没有 Harbor push 凭据，第一次新 app tag 推送被拒绝（no basic auth credentials）；没有将密码复制进沙箱，也未改远端已发布 tag。下一步使用现有运维侧认证推送同一已验收镜像。共享沙箱镜像未变化。
- PG18 备份重试已能正常连接并输出 763,547,648 字节，但触及 300 秒保护时限。该 dump **不完整、未验证，不可用于恢复**。精确临时 helper 已回收，临时凭据已移除；未更改数据库内容、DNS 或 daemon。后续须保持低资源额度，扩大合理时限或核实既有可恢复备份后重做验证，不通过则不切换。
- 正式 `/api/v1/auth/config` 返回 `registration_mode=invite_only`。没有为验收关闭邀请策略、直写数据库创建用户或复制现有浏览器登录态。已请求用户提供允许两个普通验收账号注册的邀请链接/安全登录方式；取得之前停止生产切换，保留现有版本。隔离 canary 不使用生产密钥/数据，其 A/B 账号不能直接登录正式环境。
- 独立 SDK 在最终 server/PG 测试完成后已停止，当前无 task-scoped build 容器；PG18 测试容器已移除。仍保留私有 canary、审计文件和历史产物供后续验收，不全局 prune、不删用户会话。

## 2026-12-09 后续门槛补齐（本地/独立预发布，仍未上线）

- 新增 `SourceLease` 从写快照前一直保护到 SQL Queue 提交确认；去除“SELECT 查不到就删”的提交歧义竞争。回收仅处理带本模块 receipt 的版本，24 小时最小年龄、轮转限批、OS 文件锁与跨进程配额锁；未知项/坏 receipt/DB 错误均拒绝删除，不递归删除账户目录，不处理历史产物。
- SDK v41 `go test -p=1 -tags anydoc ./internal/skillbundle ./internal/application/repository ./internal/application/service ./internal/container` 全部通过。独立 PG18 再跑真实迁移和提交竞争通过：GC 主键墓碑会等待 COMMIT/ROLLBACK；已提交生产者保留、回滚孤儿可回收、迟到 Queue 不可复用 UUID。结束只移除自建 PG 测试容器。
- 源码依赖通道代码已补入：可信静态规划器只读取受控源元数据/源码归档和清洗声明；构建依赖只下载 wheel。下载容器销毁后，在独立 `network=none`、不含技能/用户参考文件/代理的容器执行 PEP517，导出 wheel 回到数据解析环节，最终技能仍断网安装与运行。来源、摘要、构建依赖与缓存摘要纳入私有锁定记录。Windows 静态解析/恶意归档/URL/约束/摘要边界测试已真实通过；完整源码包业务验收尚待新候选。
- 明确支持边界：直接 registry 依赖选中的 `.tar.gz` sdist 可引导构建；源码构建依赖必须有兼容 wheel。仅传递依赖需要源码、动态构建依赖缺失、源码 hash-lock 转换、in-tree backend、非受控源或系统库缺失均明确失败，不开放网络、不执行 apt/sudo。没有修改共享镜像。依据 [pip 构建系统接口](https://pip.pypa.io/en/stable/reference/build-system/) 与 [sdist 归档规范](https://packaging.python.org/en/latest/specifications/source-distribution-format/)，不是将 pip download 直接放开为可执行源码的联网安装。
- 服务端新增可选安装账户白名单，供正式小范围启用；只限制新完整包安装/重试，不改变已有版本的运行、预览、取消或卸载权限。默认功能开关仍关闭，不自动安装或授予用户技能。
- 新账户任务按钮回归先复现失败（A 忙碌状态未在切换 B 后重置），随后修正账户变更时的代际和 busy 重置，旧 finally 不会清掉 B 的新请求。五个实际存在的前端测试文件共 **23 项通过**，类型检查及 Vite 生产构建通过（6978 modules，保留原大 chunk 提示）。未改全站布局/模型/智能体设置。
- 发现并补正构建准入 CPU 预留：合计包含任务 1 CPU 和同时运行的导出器 0.25 CPU，不能只预留 1 CPU。Linux 定向回归/新候选重编译待执行；没有扩大 Rootless 总额度。为降低开发占用，仅将本次独立 SDK CPU 从 2 降至 1，6 GiB/512 PIDs 不变。
- HTTP 运行探针补强：只采纳本次请求之后的新消息，Python/Node 额外要求新 SSE 中的真实工具 stdout 标记，避免旧产物掩盖失败。无头浏览器新增新市场 ZIP 的键盘安装、202/未就绪状态、进度→ready 与私有参考文件断言；扩展项尚待运行，不能将原基本 PASS 当成新增项已通过。

当前仍需：新候选的源码依赖完整链路、故障/版本/资源/回收矩阵、最终回归及发布保护演练。未更新生产 Job、未做生产迁移、未推送镜像或 Git 提交；Docker/WebODM/docreader/生产 DB、Redis 和共享沙箱镜像未改动。

### 新候选和新增真实验收

- app rc4：`8103c4622096`，UI rc3：`e67e731facac`，仅用于本次独立 Rootless canary，基于原 app `9df488...` / UI `602a17...`，均未推送或部署到生产。替换 canary app 前检查无未完成构建或资源租约，保留原 DB/Redis/JWT/个人存储及会话，原镜像保留。修改的只有该测试 app/UI。
- v42 五包（bundle/bridge/service/handler/container）、v43 sandbox/bridge 回归及 `anydoc` 候选编译通过。Python 解析器还在**固定真实沙箱镜像**中执行了 6 项静态解析/恶意归档边界测试，全通过；未执行 fixture 的 setup.py。独立 SDK 中 Python 3.11 不满足此测试前提而跳过，不将该跳过冒充为 Python 3.12 验证。
- UI rc3 基本无头链路重新通过。新市场 `acceptance-source.zip` 经真实浏览器键盘点击安装到本人账户：HTTP 202、初始非 ready、最终“可使用”、参考 JS 预览、390px 窄屏不越界、Escape 关闭、`@` 列表可见及原 CSV 下载回归全部通过。源码依赖为受控 PyPI 的 jsmin 3.0.1 sdist。首次样例将展示 manifest 放在 ZIP 内而非当前市场约定的旁置 JSON，导致标题匹配超时，尚未点击安装；修正测试 sidecar 后通过，不据此修改产品 UI。
- 新增运行断言实际拦住了一次失败：旧第一会话的新工具结果 `success=false`，错误“个人技能准备状态不可确认”，不存在新 stdout；因此不采信旧 CSV 作为成功证明。只读检查确认原两个空闲超过 TTL 的 canary 会话容器已被正常清理，定位为 Connect 在个人制品准备刷新活动前触发 idle sweeper 的竞争。已补新个人沙箱的 Connect/Restore 活动刷新及旧沙箱不变的回归；rc5 与真实恢复验收仍在执行，未以放宽断言跳过。
- `personal-skill-resource-check.py` 在新建 128 MiB / 0.25 CPU / 32 PIDs、network=none、RO root/drop ALL 的 actor/peer 中实测：16 MiB tmpfs ENOSPC、PIDs EAGAIN、CPU `nr_throttled` 增加、300 MiB 分配触发自身 cgroup OOM（137/OOMKilled）。peer 哨兵文件和进程不变，所有先前运行容器保持相同 ID/image/running；测试容器按精确 ID+label 移除，无全局 prune。原 Docker/WebODM 未操作。

### rc5 会话恢复、源码依赖运行与下载

- v46 sandbox 全包通过，保留 `anydoc` 的 app rc5 编译及镜像构建通过，镜像 ID `e3dcf1656182`。只替换私有 canary app，DB/Redis/密钥/版本/pin 均保留；独立 SDK 确认只剩 sleep 后已停止。
- TTL 恢复问题修正后，原第一会话重新准备并成功执行 Python，新的工具结果 `success=true` / exit 0 / stdout 标记正确。该轮探针仍失败，因为要求旧内容重复附着到新消息，和现有 `ArtifactCollector` 的 path+hash 去重约定冲突；未修改产品去重逻辑。随后固定协议桩只为 4 个固定样例增加受严格 32 位十六进制 nonce 约束的副本文件名，使每次下载必须对应新路径、新消息，保留 fresh stdout 断言，不用旧附件掩盖新失败。
- rc5 上 Python/Node/Bash 的新 nonce 文件均经真实 agent/tool 执行、鉴权 HTTP 下载及文件名/完整内容/SHA-256 复核通过，B 越权 404、匿名 401。
- 源码样例首次执行撞到既有“每账户两个会话”限制而被拒绝，没有扩大平台/用户容量。改在原第一会话运行 jsmin 技能，和 six 技能使用不同目录/venv；未删除或改写已有对话。原先未成功分配的额外逻辑测试会话保留审计记录。
- 源码样例真实执行及 nonce 文件下载已通过，stdout `personal_source_runtime_passed`、exit 0、产物内容 `var answer=40+2;\n` 和 SHA-256 均正确。该结果补齐了 jsmin 3.0.1 sdist 的“市场 ZIP → 受控下载 → 依赖专用断网构建 → 私有制品 → 会话准备 → 脚本导入/参考读取 → 鉴权下载”正向链路；不是仅安装状态 ready 或数据库行证明。
- 再只读核对 SN550-10 rootful WebODM 六个容器仍 Up 4 weeks，`uavproinst` Up 4 hours，均未操作。生产 WeKnora app/frontend/docreader 最近 Consul 检查均 passing，未部署生产。

仍待：源码产物的浏览器点击下载、受控 TTL 复现/复测、A/B 不同版本与失败升级/取消/进程重启/卸载矩阵、真实无引用回收/最终回归和生产保护演练。

- 后续独立 headless 运行 `headless-ui-rc3-rc5-downloads` 已通过：真实登录、个人参考预览、CSV 下载、源码依赖产物 `source-result.js` 的点击下载/文件名/17 字节内容/哈希，以及聊天 `@` 五技能列表；无 pageerror，退出 0。原临时 fixture 凭据只通过受限文件复制供自建 headless profile 登录，未读取用户浏览器 profile 或控制鼠标。
- 已查看 390px 私有文件预览截图，参考文件/操作均在抽屉内；测试只保证本次私有预览抽屉不越界，不把既有工具箱整页的桌面最小宽度称为已改成响应式。
- `personal-skill-ttl-check.py` 真实通过：先核对精确 app/PG CID、私有 DB 名、无安装租约/非终态任务和测试账户/session/owner 标签，再回溯该测试会话的 root-owned 活动标记，仅重启本 canary app。新进程无 sweep 缓存时同会话重新执行 jsmin、生成新 nonce 产物并鉴权下载成功，原会话容器 ID/image/running 保持不变。普通 UID1000 不能设置任意过去时间（首次模拟被 EPERM 拒绝、当时未重启 app），已改为仅测试控制器 UID0 回溯，未放宽用户权限或修改 daemon TTL。生产未重启。

## 2026-12-09 接线阶段（短维护范围已确认，未发布）

- 用户同意全部验收通过后仅维护 WeKnora 前后端；不修改 Docker、WebODM、docreader、数据库/Redis 或其他服务，不改共享沙箱镜像。最初内网不可达，用户重新确认 UniVPN 后 Nomad 与 SN550-10 SSH 恢复。SN550-10 Rootless 无其他运行任务时才恢复独立 SDK，沿用 2 CPU / 6 GiB / 512 PIDs；rootful WebODM 仍 Up 4 weeks，另有现存 `uavproinst`，均未操作。
- 新增应用生命周期装配、独立构建工作池、个人版本技能源、每次使用撤权检查、新会话独立技能 tmpfs 与私有制品准备。只对带新能力标签的新容器把用户 shell/file/PTY 固定为 UID 1000，控制器准备使用 UID 0、只读根目录/断网/drop ALL 不变；旧容器保留原用户和状态，完整技能要求新建对话，不重建存量容器。
- 可信 Python 还原器只在根拥有的私有目录操作，校验流摘要、文件数/大小/路径/链接后原子启用，私有回执不作为授权。准备后再次检查个人会话授权，卸载竞争不能启动命令。新增 Peek 不在列表阶段提前固定所有版本；`@` 请求/缓存带会话 ID，并校验会话 Web 归属、跟随已固定沙箱与技能版本。
- v27 独立 SDK 11 包定向回归通过；v28 资源准入门禁变更后 4 包回归通过；v30 repository/service/handler/sandbox/skills/container/router 定向回归通过（container 无匹配用例，仅编译/vet）。源归档 v30 SHA-256：`1e1807ec04bd08a1379de3141a9977b10a4d08ab961d0a1643c19d96a96d6b00`。新增测试覆盖装饰器转发、恶意制品、UID/旧会话兼容、仅使用时固定版本、跨账户/会话拒绝、升级换镜像后旧会话版本保留和撤权竞争。
- 前端新增真实阶段、取消/重试、升级保留旧版、本人快照说明/参考文件预览、过期请求与账户切换失效。市场/个人安装及会话缓存相关 16 个测试通过；`resourceCache.test.ts` 此轮须单独重跑（错误传入的不存在文件不计覆盖）。类型检查通过；加入会话参数后的生产构建通过，6978 modules，有项目原有大 chunk 提示；随后账户切换按钮状态小修仍须最终重建。项目未提供独立 lint 脚本。WSL 全服务测试因缓存不全持续下载模块，32 分钟后停止其准确识别的本任务 Go 测试进程，转用缓存完整的隔离 SDK；不报告 WSL 全服务通过。
- `cmd/personal-worker-check` 改为正式 Installer → **真实独立 Redis 7.0.15** → 独立工作池 → 构建器 → 实际 Skills Manager/SessionBoundManager → 双会话文件读取。测试 Redis 只在 SDK 内监听私有 Unix socket，port=0、无持久化、64 MiB，未安装宿主服务或连接生产 Redis。v29 首轮已完成 Python 构建，但真实会话发现 Langfuse 装饰器隐藏准备能力而失败；不算通过。已补转发及测试，v30 使用新私有 socket/账本/目录重跑，Python 目录包、Node 包装 ZIP 均通过真实 Redis 构建及两个独立会话执行，输出 125/7200000；UID1000、初始技能/产物不共享、另一账户拒绝、重复准备均核验。日志 `personal-bundle-probes-20261208/runtime-probe-v30.log` 最终为 `personal_worker_probe_passed`。本次探针容器已清理，v29/v30 测试 Redis 均通过各自 Unix socket 明确关闭。尚非 JWT、浏览器或 HTTP 下载证据。
- PG 18 独立实测：使用现网同类 Spilo 18 镜像 digest `2f800cb4040f2cb040eec544a6dfdbc8537f8ff2e9d314859346db546857c6f7`，独立 1 GiB / 0.5 CPU / 128 PIDs、只读根目录、network=none、私有 Unix socket。最新 138 增量（含后端快照）、旧指令保留、跨账户外键/同名索引/禁止上传源、重复应用、并发全局认领及有数据降级拒绝均通过；结束只移除本次精确标签的临时 PG 容器，未接触生产 PG。可重跑脚本 `scripts/sws/personal-skill-pg18-check.py`，v32 归档 SHA-256 `f3e965a8996df1b2764a7de471bc2da724cea6052b8cc20a43899b0363710c10`。
- 新增构建结果持久化后的 Finalize：保留已发布制品，清理失败/取消代际的精确对象，磁盘代际墓碑阻止迟到写入或暂存复活，清理失败保留全局租约。Windows bundle/bridge 全包通过；SDK v33 全 Go 回归仍在执行。已发现桌面模块缺缓存、SDK Python 缺 ensurepip、SQLite 全套迁移断言仍为 53：仅在独立 SDK 安装 Python venv 测试工具，SQLite 断言升级至 54 并增加新表/列检查，待重跑，不删断言、不修改共享镜像。新增发布候选二进制保留线上 `anydoc` 构建标签；app/UI 派生镜像基于实时线上 digest。

**当前仍未通过的发布门槛：**最终候选全部矩阵、资源/故障恢复与无引用制品回收、Python 源码依赖构建、生产发布保护。隔离应用、真实 JWT/RBAC 与下载、基本无头浏览器链路及服务端全回归已有下述证据，不再视为未接通。未触发任何生产维护，未提交/推送 Git。Python 目前 wheel-only，sdist/单独 pyproject.toml 不支持且明确失败，不声称已完成全部设计。

### 隔离应用预发布已取得的证据（v34–v38，未切换生产）

- 新建专用 Rootless 网络与 PG18/Redis8.6.2/app/UI；仅绑定宿主回环 28080/28180，数据、账户、密钥、队列均独立，不复制生产凭据。PG 初始化默认只允许回环，首轮 app 连接失败；只在该新测试 PG 中加入 `samenet` + SCRAM 规则并重载，未动生产 PG。随后 app `/health` 返回 200，最新迁移 `138|f`（clean）。自有启动脚本已同步该规则。
- 真实注册/登录 A/B、JWT 及 SystemAdmin 平台默认沙箱配置通过。市场 Python 目录包（six 1.17.0 + CSV）、Node 包装 ZIP（ms 2.1.3 + 参考文件/模板）、Bash 目录包和纯指令均经 HTTP 安装；复杂包返回异步任务，重复点击复用任务，经真实独立 Redis/worker 激活。B 列表为空，读取 A 任务/版本文件被 404 拒绝。
- 通过真实 `agent-chat`、当前 Skills Manager、会话沙箱和产物收集器运行 Python/Node/Bash，实际鉴权下载 `cost-summary.csv`、`calendar-report.txt`、`bash-result.txt`。核对 HTTP 200、attachment 文件名、完整内容和 SHA-256；B 下载 404、未登录下载 401；聊天 `@` 会话列表可见且 B 伪造会话拒绝。
- 上述使用专用**确定性 OpenAI 协议桩**（独立 128 MiB / 0.125 CPU、无宿主端口，仅三个固定脚本命令），验证工具链，不是模型质量或农业结论评估。日志仅在私有运维目录 `http-install-v37.log`、`http-runtime-v38.log`。A/B 临时凭据只在私有 canary 文件中，未写入仓库或输出。
- v33 全 Go 回归实际执行结束，不能报告全绿：桌面模块缓存缺失；SDK 缺 ensurepip；SQLite 测试预期旧版本 53；服务端一个重排测试耦合部署 YAML；MHTML 与 VitePress 测试夹具未同步；模型快照测试临时 DNS 失败。SQLite/ensurepip 两包重跑已通过；重排测试改为独立配置夹具，保留未配置回退及显式配置两项断言，不修改用户模型/智能体 YAML；缺失夹具已同步。保留 `anydoc` 标签的服务端全回归进行中，仍待结果。
- 前端明确传入实际存在的 5 个文件，22 个测试通过；账户切换的任务按钮及 MCP 迟到反馈加固后须最终类型/构建和浏览器验证。派生候选镜像尚未推送或上线。
- 复核生产 Consul：weknora-app / weknora-frontend / weknora-docreader 的现有检查均 passing；未更新任何生产 Job。剩余门槛包括最终候选回归/浏览器、故障恢复/版本/资源/清理矩阵、未完成依赖类型和生产发布保护；已有成功证据不代替这些门槛。

### 保留 AnyDoc 的全服务端及无头浏览器复核

- SDK 执行 `CGO_ENABLED=1 GOMAXPROCS=2 GOPROXY=off go test -p=1 -tags anydoc ./internal/... ./cmd/server` **全部通过**，`server-go-v38.log` 无 FAIL、命令退出 0。缺失测试夹具补齐后通过，模型快照 DNS 恢复后重跑通过；没有跳过相关用例。此结果不包含尚缺桌面模块依赖的 `cmd/desktop`，不称为整个仓库所有平台全绿。
- 新 app rc2 二进制及派生镜像构建完成（只含正常日志查询的小修），未替换现有 canary app rc1 或生产 app。UI rc2 包含最新账户切换加固，派生镜像 `c4fe2cfba31f`，仅替换本次私有、无状态 canary UI；生产 UI 未动。
- 用户明确要求无头浏览器、不控制鼠标。使用已安装 Chrome 的独立 headless 实例与全新临时 profile，启用浏览器沙箱，只允许回环 canary 资源，不连接用户既有 Chrome。首轮 SSH 转发 reset 已重建并加保活；`/login` 为仓库设计的统一登录占位页，使用既有 `/login-back` 及自建验收账户真实登录，不改登录策略、不注入伪造认证状态。
- 最终 `personal-skill-browser-check.cjs` 通过实际 SPA 点击链路：本人已安装四项 → Python 参考 CSV 私有预览（完整文本断言）→ 产物页 → 点击下载 `cost-summary.csv`（attachment 文件名、10 字节内容、SHA-256 与真实 HTTP 证据一致）→ 打开所属会话 → 输入 `@acceptance` → 显示本人四个技能（含中文标题“验收成本分析”）。无 pageerror，运行退出 0。截图/下载位于本机私有任务目录 `headless-ui-rc2-flow/`，没有操作用户鼠标或生产窗口。
- 脚本首次固定登录页/状态文字/重复隐藏输入框的假设已根据源码和实际 DOM 修正，保留精确断言；通过后不把这些测试夹具问题当成产品修复。通过 SPA 导航避免路由拦截关闭缓存后每次冷加载大包导致的隧道超时。
- 所有编译和回归结束、确认 SDK 内只剩 sleep 后，仅停止本次开发 SDK，释放 2 CPU/6 GiB 声明预算；源码/缓存保留。canary PG/Redis/app/UI/mock 与两个本人会话仍在，用于后续故障和版本验收。Docker daemon、WebODM 和生产 WeKnora 均未重启。

## 本轮：个人安装 HTTP 适配器（未启用生产）

- `PersonalSkillInstaller` 只接受市场 ID，经安全快照、个人私有存储和持久化任务账本提交完整包；不执行用户脚本、不等待依赖安装，不增加个人上传能力。HTTP 用显式注入接入，默认未注入仍走原纯指令流程，应用启动接线尚未完成。
- 复杂包返回 202 和个人任务；状态/取消/重试、不可变版本文件清单/文本预览使用独立前缀。账户从 Web Principal 获取，任务响应不含存储对象、控制面路径或租约。卸载后版本预览撤权；卸载原子取消待发布任务，清理能力/资源租约保留，不能让后台任务恢复已撤销授权。
- 相同待安装源复用任务，已成功且摘要/基础镜像相同则复用 ready 任务；失败升级不覆盖旧成功版本。旧纯指令升级期间保留原指令，并附新任务进度。
- 新增 HTTP 适配器测试覆盖目录/市场 ZIP、202 与重复点击、跨账户/未登录拒绝、禁止上传/任意 URL、不可变参考文件、路径穿越、取消/重试/卸载、预制运行目录拒绝和旧指令升级。仓储新增卸载与发布竞争、保留清理租约及 ready 幂等测试。
- WSL 仓储 `TestPersonal` 回归通过；service/handler 因本机模块缓存不完整不能离线编译，转独立 SDK 测试。v25 首轮暴露测试夹具目录权限不满足私有存储要求：仅调整夹具为独立 0700 子目录，不放宽生产存储校验。v26 SDK 执行 `CGO_ENABLED=1 GOMAXPROCS=2 GOPROXY=off go test ./internal/application/service ./internal/handler ./internal/application/repository ./internal/router -run TestPersonal -count=1` 通过；前三包执行相关测试，router 仅编译/vet（该筛选无用例），不将其报告为路由鉴权验收。
- 收尾只读复核 Nomad：app `418910`/allocation `fcbe6b45-e752-0af2-8da8-e884e4984a99`，frontend `419056`/allocation `3456817e-5c69-f9c6-32bc-592f43c49e4c`，docreader `376124`/allocation `fea3b8e8-23cf-065e-4535-1d1b73b299e9`，均 ClientStatus=running，Job index 未变。app/frontend 仍是 Count=1、固定 8080/18080，不能直接承诺无中断替换；本次未复采完整 Consul/业务健康矩阵，不作为发布放行证据。SN550-10 六个 rootful WebODM 容器仍 Up 4 weeks，未重启。
- 回归结束确认独立 SDK 仅有 `sleep` 后停止该 SDK，二次 inspect 为 exited；不删除源码、缓存或测试记录，不停止其他容器。未提交或推送 Git。

**边界：**这里的 HTTP 测试使用 Gin/httptest 与测试身份上下文，不等于预发布 JWT/RBAC、Redis 消费、浏览器操作或产物 HTTP 下载验收；正式会话准备、界面和应用启动仍须接通。原 Docker/WebODM、生产 DB/Redis、Nomad Job 与共享沙箱镜像没有变更。

## 2026-12-09 01:08（Asia/Shanghai）正式构建适配器实测

`cmd/personal-worker-check`（v23 源模块 + v24 探针修正）在 SN550-10 实测通过，日志位于私有运维目录 `personal-bundle-probes-20261208/worker-probe-v24.log`：

```text
personal_worker_python-fixture_market_dir_build_restore_and_owner_guard_passed
personal_worker_node-fixture_market_zip_build_restore_and_owner_guard_passed
personal_worker_probe_passed
```

此探针创建独立私有测试市场，分别发布 Python 目录包、单层包装 Node ZIP（不是个人上传），经真实快照、私有存储、SQLite 任务账本、`PersonalSkillWorker.Handle`、正式 Docker 构建适配器、固定镜像及受控源完成构建和激活，再在新断网容器还原私有制品并执行脚本。读取参考 CSV 的 Python 输出为 `125`，Node 依赖输出为 `7200000`；另一账户解析授权/打开制品均被拒绝。测试数据与资源仅归本探针，清理失败会使探针失败并保留恢复信息。

**边界：**这不是 HTTP 市场接口、真实 Redis 队列消费、生产会话分配器、浏览器 `@` 或鉴权下载验收。应用启动接线、会话准备和界面仍未完成；sdist 仍不支持。七包回归和以上构建器实测通过不代表整项功能已完成或可以发布。已向用户询问“先确认无中断切换方案”或“验收后安排 WeKnora 短维护窗口”；答复前不切换生产入口。

探针结束后复核任务容器无残留，独立 SDK 内仅剩 `sleep`；随后只停止该开发 SDK 释放保留资源，源码、编译缓存及测试记录仍保留，可继续开发时恢复。没有停止生产服务。

## 2026-12-09 00:55（Asia/Shanghai）阶段检查点

- 正式 `DockerPersonalSkillBuilder` 初稿已实现：不可变源快照 → 清洗声明/锁 → 受控下载 → 独立断网构建 → 冻结导出 → 私有制品。**尚未接入应用启动/市场入口，未完成该适配器的完整业务验收**；当前 Python 仅走 wheel，sdist 离线构建仍未实现，不能报告全部依赖类型已支持。
- v22 SDK 七包定向回归通过：bundle、bridge、types、repository、service、handler、sandbox，筛选 `Test(Personal|Published|Private|Dependency|QueueDefinitions)`。Windows 轻量模块测试/vet、WSL 仓储/类型回归和 `git diff --check` 通过。当前命令未启用真实 PG fixture；此前 PG 15 证据不包含新增 `build_backend_json` 草案字段，该增量仍须重新真实验证，PG 18 预发布也未完成。
- 新增个人/全局配额预留的临时文件、npm v2/v3 锁清洗、完整源快照 tar 转换、下载缓存路径白名单、特殊 IPv6 拒绝及原始后端快照。租约过期且无法清理时任务转失败并说明待恢复，但名额仍保留，不能与未回收构建重叠；相关测试通过。

### 正式 Docker API 实机证据

`cmd/personal-build-check` v20 实机依次输出 `engine_bridge_and_frozen_tmpfs_export_passed`、`engine_offline_fixture_passed`、`engine_frozen_prepared_artifact_verified`、`personal_build_engine_probe_passed`。经正式 Docker API 下载 six、导出冻结 tmpfs、在新断网容器安装/读取 CSV，校验私有制品；结束后查询确认 `weknora.personal.build=true` 无残留容器。后续 v22 的退出确认/状态保护等仍须在完整集成中重跑，不以旧探针代替新代码最终验收。

实机发现 Docker 归档 API 未包含 tmpfs，已取消该导出方式：构建 PID 1/脚本用 UID 1000，先冻结整个进程树，再由同一任务的可信导出容器经 `/proc/1/root` 读取实际挂载。没有宿主机挂载/socket、额外能力或外网；仅此已冻结任务的辅助进程共享 PID 视图，用户运行会话仍独立。构建 1792 MiB/448 PIDs + 导出 256 MiB/64 PIDs，不超过总 2 GiB/512 PIDs。只执行固定 tar 命令，出口须确认退出与清理。

首次探针在 main 前因缺少 gojieba 词典资源退出，未创建容器；仅复制 SDK 既有开发资源并设置探针 `JIEBA_DICT_DIR` 后恢复，未修改应用全局初始化或宿主机/生产配置。临时 PG 实例已单独停止；开发 SDK 保持原限额。

### 发布边界与剩余工作

只读复核：app ModifyIndex `418910`，镜像 digest `9df48867accc69981b061da31f6ae82623a8d5cd43153bab91174ca3ef889741`；frontend ModifyIndex `419056`，镜像 digest `602a172c810921c270365a83219998e2e071ed244bcae602dc21cea1696b2fff`。两者 running、Count=1，app 为 host 固定 8080，frontend 固定 18080。直接替换会中断对应实例，不能称为无损滚动；未提交 Nomad 变更，未复采全部 allocation/Consul/HTTP 健康。

仍须补齐市场/任务 API、个人预览/聊天 `@`、每会话准备、异步界面、ZIP/Python/Node 完整流程、A/B 权限及会话隔离、实际 HTTP 下载和 PG 18 预发布。发布前须确认维护窗口，或先审批无中断入口切换方案；不得擅自修改宿主机 Nginx、Stop/Purge Job。**未上线、未执行生产迁移、未提交/推送 Git、未修改共享镜像或重启既有 Docker/WebODM/docreader。** 用户原有 `config/builtin_agents.yaml.old.261113` 保留。

## 2026-12-08 23:36（Asia/Shanghai）阶段记录

UniVPN 已恢复；SN550-10 `172.16.1.132` 的 `dev/22` 已连接。以下是本轮新增证据，不覆盖后面的断网阶段历史限制。

- 持久化构建 outbox、独立 Asynq `personal_skills` 工作池、全平台构建租约、心跳、代际 fencing、超时、重放、取消/有限重试及清理后释放已实现。构建适配器及应用启动接线仍未完成，不能据此开启安装入口。
- 私有制品按构建 token 分开存储，旧取消任务的残留不能锁死重试版本；发布必须匹配当前 token。存储每次写入检查实际磁盘余量，默认保留 1 GiB；完整包声明清洗和冻结后制品 tar 校验模块已落地并通过单测。
- SDK 对当前源代码的六包定向回归通过：`internal/skillbundle`、`internal/skillbridge`、`internal/types`、`internal/application/repository`、`internal/application/service`、`internal/handler`，筛选 `Test(Personal|Published|Private|Dependency|QueueDefinitions)`。此前 handler 未验证的限制已经解除；不代表完整后端 `go test ./...` 已通过。
- WSL Linux 同筛选的 bundle/bridge/types/repository 回归通过；Windows 两个轻量模块的测试、`go vet` 和 `git diff --check` 通过。
- SDK 内单独下载并解出 PostgreSQL **15.20** 开发二进制，未在宿主机安装服务；临时数据库只监听 SDK 内私有 Unix socket，不发布端口。真实 138 增量、旧指令保留、跨账户外键/同名索引/禁止自定义上传源、重复应用、并发全局认领及有数据降级拒绝均通过。现网使用 Spilo 18 镜像，**PG 15 开发验证不替代 PG 18 预发布验收**。

### 真实 Rootless Docker 探针

- 主机：SN550-10；固定现有基础镜像 `172.16.1.122/weknora/weknora-sandbox@sha256:a731f1645d95a2ea0422352123311d21fc2233277e45c05076009bb38275dd70`，未改镜像、配置发布指针或已有容器。
- 代码：`cmd/skill-bridge-check`、`cmd/skill-proxy`、`internal/skillbridge`，同步归档 `full-bundle-validation-v14.tgz`。日志仅位于服务器私有运维目录 `personal-bundle-probes-20261208/probe-v14.log`，最终标记 `isolated_dependency_bridge_probe_passed`。
- 两个新容器均为 `network=none`、只读 rootfs、drop ALL capabilities、no-new-privileges、0.5 CPU / 384 MiB / 128 PIDs；`/tmp`、`/workspace` 仍 noexec，仅技能目录/下载 helper 专用 tmpfs 可执行。运行容器无 helper/代理。
- 实际从受控 PyPI 下载 `six==1.17.0`、npm 下载 `ms==2.1.3`；在另一个断网容器创建 venv、离线 pip/npm ci 后真实运行。Python 读取 CSV 生成总额 `125`，Node 加载依赖生成 `7200000`。
- 实测基础镜像没有 Node/npm，未覆盖共享镜像：从固定 npm 源解析 Node **22.23.5** / npm **10.9.11**，验证 SHA-512，再以私有制品复制到技能目录；包管理器/脚本均不在宿主机执行。
- 公网 `1.1.1.1:443`、内网 `172.16.1.122:18080`、元数据 `169.254.169.254:80`、回环 `2376` 直连均被拒绝；运行阶段回环 `8080` 无代理。该探针未覆盖真实账户 A/B、完整 ZIP 市场安装或 HTTP 产物鉴权下载，**这些仍待验收**。
- 曾发现并修正：tmpfs 默认 noexec、pip Simple API 媒体类型、npm user/global 配置路径重复、no-store 导致 npm 离线缓存缺失。工具链下载改为有界私有临时数据文件，先验摘要再解包，避免限速解包反压影响 HTTP 超时；慢速受控源仍须按期限明确失败，不能重试时开放网络。

### 现网保护与剩余门槛

只读采集时目标 Nomad 三个 Job 均 running：app ModifyIndex `418910`、frontend `419056`、docreader `376124`。随后再次确认 SN550-10 rootful WebODM 六个容器均 Up 4 weeks；未重启、停止或改写它们。SDK 保持原 2 CPU / 6 GiB / 512 PIDs 限额；探针仅删除自身创建的容器。

**未执行生产迁移、应用/前端发布、共享镜像修改或 Git 提交。** 仍需完成正式 Docker 构建适配器、安装/任务 API、版本预览/`@`/会话准备接线、界面异步状态、隔离预发布及真实 HTTP 下载。临时 PG 开发服务器需验证结束后仅停止其自身实例；正式发布前重新采集 allocation、Consul、现网健康和活动任务，不能沿用以上快照直接发布。

## 断网阶段历史记录：基础代码

- `internal/skillbundle/`：从受约束的市场 ID 解析目录/ZIP，流式规范化快照，保留脚本、参考文件及依赖声明，生成完整内容摘要；限制路径、链接、冲突项、文件数及大小。
- 同一模块的私有本地存储：每次操作从认证解析器获取账户，独立命名空间、不可变版本、读前摘要校验、写入配额和操作系统锁；Unix 检查私有目录权限并同步父目录。
- 配置校验：安装、构建、运行准备默认关闭；启用须具备私有绝对存储路径及 digest 固定的基础镜像。当前配置模块尚未接入正式安装流水线，设置开关不会使未完成能力自动就绪。
- 个人版本、持久化任务、全局构建租约和会话固定记录模型；增量迁移为 PostgreSQL 138 / SQLite 54，旧指令安装保持兼容，禁止有个人数据时直接降级删除。
- 版本仓储：原子排队与待安装版本、重复请求去重、取消保留原版本、会话固定和卸载后撤权。完整包不通过旧 builtin 指令路径暴露给智能体。
- 安装参数校验前移：即使已经安装，也拒绝自定义文件/URL/owner/sandbox 参数；合法 `{}` 重复安装仍幂等。该 HTTP 修改仍须完成 handler 回归。

上述能力仍是基础模块：受控依赖网关、真实 Python/Node 构建、队列消费/恢复、会话准备、完整包 `@`/预览与进度交互尚未接通，不能把版本仓储测试当作真实沙箱执行证明。

## 已通过

- Windows Go 1.26：`go test ./internal/skillbundle -count=1`、`go vet ./internal/skillbundle`。
- 本地 WSL Linux Go 1.26 / CGO：`go test ./internal/skillbundle ./internal/types ./internal/application/repository -run 'Test(Personal|Published|Private)' -count=1`。
- 上述测试覆盖跨账户读/取消拒绝、待安装不可执行、取消升级保留旧指令、会话固定及归属、卸载撤权、SQLite 真实增量迁移/约束/降级保护，以及 PostgreSQL 迁移语法解析。PostgreSQL 语法解析不等于真实 PG 升级验收。
- 扩大回归中的 `internal/types`、`internal/types/interfaces` 和 `internal/application/repository` 包测试通过；检索器子包及 handler 的完整回归尚未通过。
- 前端 14 项现有个人市场、中文名称、预览和聊天 `@` 测试通过；`npm run type-check` 通过。现有测试输出包含 `expose() should be called only once per setup()` 警告，本轮未修改前端或消除此警告。
- `gofmt` 与 `git diff --check` 通过。业务改动未提交、未推送。

## 环境限制与未通过项

- Windows 下完整后端缺少 CGO 编译环境，`pg_query.Parse/Deparse` 编译失败，改用本地独立 Linux SDK 验证，没有修改代码或跳过测试来绕过 CGO。
- 扩大 Linux 回归在 `GOPROXY=off` 时发现本地缓存缺少检索器、配置及沙箱 SDK 等依赖，相关包 setup 失败。未将这次完整命令报告为通过；handler 参数校验尚未取得完整运行验证。
- 测试环境问题已修正：Go `testing.TempDir` 的编号子目录可能为 0755，存储测试显式创建 0700 根目录，不放松生产权限校验；会话测试采用现有 `Session.BeforeCreate` 实际生成的 UUID，不假定传入 ID 会被保留。
- 用户后续明确断开 UniVPN，已停止内网连接尝试。真实 Rootless 网络限制、离线依赖构建、资源隔离和产物下载均未验收。

## 服务器操作范围

VPN 断开前，仅只读核对 SN550-10 的资源、Rootless 容器及 rootful WebODM 容器状态，并启动已有独立开发 SDK `weknora-personal-app-build-20261208`（2 CPU / 6 GiB / 512 PIDs，`sleep infinity`），未启动用户技能任务。

开发源码归档复制到了私有运维目录；以 Rootless 用户直接解压时因私有父目录权限失败，未完成同步，不能将服务器旧源码测试算作本轮新代码验收。SDK 当时已启动；VPN 断开后其状态未重新核实，待连接恢复后检查并按开发资源范围处理。

没有发布新应用/前端，没有执行生产迁移，没有修改或重启现有 Docker、WebODM、docreader、主机 Nginx、数据库/Redis 服务，也没有改写共享镜像、空间镜像指针或其他账户安装。

## 后续放行条件

继续按清单完成未接通模块，补齐 handler/完整后端回归。新增唯一索引前须只读排查同账户重复规范技能名；真实数据库迁移、存储锁及 Rootless 正负向测试必须在隔离预发布验证。VPN 恢复不代表允许直接上线；全部验收、活动任务交接及现网健康检查通过后才切换。
