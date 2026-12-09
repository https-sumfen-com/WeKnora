# 技术设计

- SN550-10 使用独立无登录账号 `weknora-sandbox` 和 Rootless Docker；独立数据目录、Unix socket、mTLS 2376 端口，不修改既有 Docker 上下文或服务。
- 专属账号总上限 8 CPU、16 GiB、4096 tasks；单会话上限 2 CPU、2 GiB、512 PIDs；初期容器网络为 none，不暴露端口、主机目录或 Docker socket。
- 平台头配置只存于平台作用域。每个空间按配置内容生成独立、不可变的受管配置；现有 `GetByID(tenant,id)` 保持严格空间过滤。会话沿用现有 pin/allocation/binding 机制，强制 session 模式。
- 平台配置发布仅系统管理员可写。空间管理员不可改写受管配置或对其执行技能安装；平台技能只包含基础镜像携带的无凭据指令。
- 先做双容器文件、进程、取消和 cgroup 验证，再做代码测试、双用户权限及真实技能验收，最后发布。生产旧镜像及 Job JSON 保留回退。
