# 生物所 WeKnora 沙箱发布配置

`weknora-sandbox.json` 是此环境的**非敏感部署配置**。构建 app/UI 和提交 Nomad Job 是两件事：镜像带程序和迁移，Job 引用环境变量与宿主机卷。不要把生产证书、私钥、完整 Job JSON 或 `.env` 复制进仓库、构建上下文或镜像。

## 构建和校验镜像

在有 Docker BuildKit 的构建机上，用同一个完整 Git 提交 SHA 构建 app 和 UI（Python 3.12+）：

```bash
python3 scripts/sws/weknora-release-preflight.py build-images \
  --revision '<完整提交SHA>' --tag '<新版本号>' --registry 172.16.1.122/weknora
```

可加 `--plan` 仅预览命令。该入口从 Git 归档生成临时构建上下文，不包含工作区未提交文件；归档中的证书、私钥和非示例 `.env` 文件会拦截构建。使用标准 `docker/Dockerfile.app`、`frontend/Dockerfile`，给两个镜像写入相同的源码标签，本身不推送或部署。app 保留 `anydoc`、`skill-proxy` 和迁移 138，前端使用锁定依赖和生产模式。不要拿旧二进制重贴新标签。

若用 `docker/Dockerfile.sws-app` / `docker/Dockerfile.sws-ui` 打包已构建的制品，传 `--build-arg SOURCE_REVISION=<完整提交SHA>`。标签是构建来源记录，不替代从该提交构建和验收。推送到已授权的项目后，在 SR850 按 digest 拉取并执行：

```bash
python3 scripts/sws/weknora-release-preflight.py check-images \
  --app '172.16.1.122/weknora/weknora-app@sha256:<digest>' \
  --ui '172.16.1.122/weknora/weknora-ui@sha256:<digest>' \
  --revision '<完整提交SHA>'
```

检查只启动一次性、断网、只读的文件探针，不启动候选应用或访问生产数据库。迁移高于 138 也会拦截：有新迁移时先走单独的备份与兼容性评审。12 月 17 日的 `2026.12.17.1` 后端只有迁移 137、缺 `skill-proxy`，不能替代这套正式后端。

## 让 Nomad 复用部署配置

1. 读取现网两个 Job；原 Job JSON 和候选 JSON 都留在 SR850 专用、归属当前运维用户的 `0700` 目录。用经过同一轮 `check-images` 的 digest 分别生成候选，**不会提交 Nomad**，也不依赖旧 allocation。

   ```bash
   python3 scripts/sws/weknora-release-preflight.py render-job \
     --job-file /path/to/private/current-app.json \
     --image '172.16.1.122/weknora/weknora-app@sha256:<digest>' \
     --out /path/to/private/desired-app.json
   python3 scripts/sws/weknora-release-preflight.py check-job \
     --job-file /path/to/private/desired-app.json
   python3 scripts/sws/weknora-release-preflight.py render-job \
     --job-file /path/to/private/current-ui.json \
     --image '172.16.1.122/weknora/weknora-ui@sha256:<digest>' \
     --out /path/to/private/desired-ui.json
   ```

2. app 原有 `weknora-config` → `/app/config` 读写挂载不变；同一个卷额外只读挂载到 `/run/weknora-platform-sandbox`。`WEKNORA_PLATFORM_SANDBOX_TLS_DIR` 指向其下的 `platform-sandbox-tls-20261208`，必须与数据库平台沙箱配置一致。`ca.pem`、`cert.pem`、`key.pem` 保留在 SR850 的 `/data/weknora/weknora-config/platform-sandbox-tls-20261208` 下；**构建 app/UI 都不需要这些文件，只有运行中的 app 使用**。前端仅换镜像，不挂载证书；不改共享沙箱镜像、数据库或登录密钥。
3. 如果从 Nomad UI 模板发布，把 `app_env` 的键值及下面的块同步到 `nomad/job-templates/weknora-app` 的既有 app `task`，保留其他设置和安装白名单。模板不读取 Git 工作区；更新模板也不会自动更新运行中的 Job。

   ```hcl
   volume_mount {
     volume      = "weknora-config"
     destination = "/run/weknora-platform-sandbox"
     read_only   = true
   }
   ```

4. 核对当前 `JobModifyIndex`，排空活跃任务，备份前一套兼容 Job 和镜像，先 Plan、再用索引保护更新。不通过 Stop/Purge 重建。等新 allocation 和 Consul 健康后，检查现网任务，随后验证原报错会话或等价会话的附件读取、执行与下载：

   ```bash
   python3 scripts/sws/weknora-release-preflight.py check-job
   sudo python3 scripts/sws/weknora-release-preflight.py check-runtime --container app-<allocation-UUID>
   ```

`check-runtime` 按 app 主进程 UID 检查证书能否读取，不打印证书内容，也不会创建沙箱。`check-job`、`check-runtime` 的 `--tls-only` 仅用于 TLS 应急配置验收，不能替代完整发布检查。还应核对系统设置：数据库中的 `sandbox.docker_enabled=false` 优先于 Job 环境变量。一次成功的 HTTP 健康检查不能替代 TLS 和真实会话验收。

本地回归：`python3 -m unittest discover -s scripts/sws -p test_weknora_release_preflight.py`。覆盖镜像来源与迁移拒绝条件、缺失或冲突挂载、保留安装白名单、前端只改镜像和应急检查边界。涉及新 MCP 连接器时，另行验证服务端身份绑定和账户隔离，静态镜像预检不能替代业务验证。

## 2026-12-17 排障记录

故障时 SR850 重建后的 app Job 索引为 `433890`（版本 0，allocation `579b1c75-80de-f4f3-cf7c-8d958659a5da`），UI 索引为 `433857`（allocation `99d7a07b-23cb-7f83-f834-47a8cb19a23d`）。两者 Consul passing、内网健康入口 200。app 已有 Docker 开关，但 Job 及其 Nomad 模板都缺少 TLS 挂载；进程 UID 1000 读不到容器内 CA，旧会话日志重复出现该错误。宿主机证书仍在，SN550-10 的 Rootless Docker 双向 TLS 检查成功。

12 月 9 日的两个 allocation 已不在 Nomad 和本机 Docker 中，未从现存事件确认精确删除时间或操作者。历史发布见[发布记录](../../specs/personal-skill-bundles/release-20261209.md)。SR850 私有运维目录 `/home/dev/weknora-sandbox-ops/20261209-personal-bundles` 仍有 `open-desired.json` 和 `ui-desired.json`；对应旧镜像需先重新确认能从 Harbor 按 digest 拉取。不要拿 12 月 8 日的 `*.pre-rollout.json` 当成 12 月 9 日已验收配置。

服务端与前端确有代码提交：`90c67205c` 加入平台受管沙箱及个人安装，`c9da05726` 统一安装入口并恢复聊天 `@`，`ef7fa4fbd` 加入个人完整技能包、依赖构建、会话隔离及迁移 138。SN550-10 的 Rootless 服务、SR850 证书挂载及 Nomad Job 属于单独的现网部署配置，删除 Job 不会删除这些 Git 提交。

### 2026-12-17 18:42 短维护

已按索引保护更新 `weknora-app`（433890 → 433924）和 `nomad/job-templates/weknora-app`（433889 → 433933）。现网及模板的差异仅为 `weknora-config` 到 `/run/weknora-platform-sandbox` 的只读挂载和 `WEKNORA_PLATFORM_SANDBOX_TLS_DIR`。没有换镜像或改沙箱数据库设置。后端新 allocation `2b4df709-1458-9006-b972-e7395334743d` 使用原 `2026.12.17.1` 镜像（ID `14f7bfb31d21…`）；Nomad 成功、Consul passing、健康接口 200，主进程 UID 1000 由新挂载完成 Rootless Docker 双向 TLS `/_ping`。其他 Job 索引及 SR850 Docker 启动时间不变，数据库仍为 138 clean。

完整变更前备份、候选 Job 和脱敏检查结果保存在 SR850 私有运维目录，文件前缀 `20261217-platform-tls-433890-`。原报错会话由用户于 18:43 重试并完成回复；该轮无 CA 或沙箱文件存储解析错误。现网配置修复不改变镜像能力；该版仍不是具备完整技能包运行能力的兼容镜像。
