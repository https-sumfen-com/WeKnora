# 剩余真实故障矩阵执行笔记

仅用于已授权的独立 canary，不能指向生产 DB/Redis、Token 或 Nomad Job。主实现与已有证据见 verification.md；本笔记是待执行设计，不代表以下场景已通过。

## 已知环境限制

- Rootless 总额度不扩大；平台每账户最多 2 个会话、全平台 6 个，且 CPU 准入 7（构建含导出器 1.25 CPU）。canary app/UI/mock/PG/Redis 本身占用此同一预算。
- 当前 A 的 first/second 两个实际容器；source 与 first 共用同一测试会话，不再申请第三个。first 已真实运行 six 与 jsmin 两个独立 venv；second 运行 Node/Bash。多余未分配成功的 source 逻辑会话留作审计，不删除。
- 现有产物按 path+hash 正常去重。运行探针使用严格 32 位十六进制 nonce 的固定文件副本，要求新消息、新文件名、fresh stdout、tool success/exit 0 及真实 HTTP 下载/内容/hash；不能以旧附件替代新执行证明。
- 若新增 B 会话使构建资源不够，只精确回收已完成的**自建** A 测试会话容器腾出本次验收预算，不扩大限额、不停止他人任务。先按 fixture 账户、session UUID、`weknora_platform_owner=sha256(web_user:<fixture-id>)`、`weknora_personal_runtime=1`、平台标签、固定 image 和无活动调用全部核对；不以名字模糊匹配。保留逻辑会话、DB pin 和已持久化产物，不删除历史文件。停止容器不释放平台 2 会话计数（List All=true），需要回收该精确自有容器后才可创建新测试会话。

## 下一步

1. 已通过：`personal-skill-ttl-check.py` 在无构建租约/非终态任务时，以控制器 UID0 回溯 A first 活动标记，仅重启私有 app，随后 source 执行/新 nonce 下载通过，原会话 CID/image/running 不变。普通 UID1000 不能伪造任意过去时间，未放宽该权限。
2. 增加可复用的单样例运行入口（现 HTTP 脚本只硬编码 A），让普通 fixture B 通过其 JWT 创建自有协议模型/智能体、安装 Bash 并真实运行；不要将 A 的模型/会话权限直接借给 B。内部协议模型固定，无真实模型质量/付费调用验收。
3. 只修改私有市场 `acceptance-bash/references/note.txt` 为 v2。A 原 v1 快照/旧 second 会话仍应输出 v1；B 新安装得到 v2，A 猜 B 版本/任务也应 404（即使 A 是系统管理员）。A 主动更新后，旧 second 继续 v1、A 新会话首次使用得到 v2。各阶段输出均鉴权下载并校验字节，B 的容器/任务保持正常。
4. A 再安装一个带不存在 Python 依赖的新快照，应明确 failed、保留 v2 active；有限 retry 后仍不假 ready。随后仅本次新市场快照添加无额外网络的有限 Node postinstall 等待脚本，在真实 building 阶段取消，等 task-scoped 容器和 lease 确认回收后再进行其他安装。
5. 用另一个受控等待安装任务，在确实进入 offline build 后仅 kill/start 精确私有 canary app CID（不 kill worker 构建容器、不改 daemon）；确认重启后 outbox/reaper 将中断任务置终态、精确清理其资源并释放 lease，旧成功版本保留、B 仍运行成功。此故障演练与 TLS/数据库/平台指针无关，不使用 update-app 的“必须无待办”正常替换入口绕过保护。
6. 卸载 A 的 Bash 后 @/版本新读取/新命名调用撤权，B 不变，A 的历史产物仍可下载。不删除逻辑会话和历史 blob。
7. 无引用回收的 store/Linux/真实 PG18 提交竞争已通过；补一次带真实 DB retention 的受控正向物理回收（只自建孤儿 UUID），以及其他 active grant/pin/task/lease 保留。不能直接以 mtime 或 SELECT-not-found 删除。
8. 最终源码的全服务端 anydoc 回归、前端类型/构建/23 用例与浏览器复核，最后再做发布 CAS/备份/活动任务/存储锁及生产小范围开关保护演练；未通过不得发布。

## 发布前另需核对

- 不能直接运行现有历史 rollout 脚本：其镜像、迁移编号和前提已过时。
- 当前生产 app 基底 9df488...、UI 基底 602a17...，正式切换前重新读取完整 digest 和 **JobModifyIndex**，而非沿用 ModifyIndex；Count1/固定端口，用户只批准 app/UI 短维护。
- 个人存储在正式 app 所在 SR850 的持久化路径需核对 0700/UID 与跨进程 OS 锁；如 NFS，必须真实锁验证，不将 SN550 canary 的本地锁当成该存储已验收。
- 新安装白名单 `WEKNORA_PERSONAL_SKILL_INSTALL_ACCOUNTS` 供小范围启用；已有版本运行/历史产物不随关闭新安装而撤销。共享沙箱镜像不变，不回退到忽略 owner/version 的旧程序。
