# 源快照与无引用制品回收补充（代码及数据库竞争测试已通过，待最终候选验收）

对应已确认任务 10，不放宽回收权限。Finalize 覆盖构建失败/取消代际的 prepared 和 staging；新增 SourceLease、DB 主键墓碑屏障和低频 GC，覆盖“快照落盘、DB Queue 提交前崩溃”及无引用版本。当前安装 defer 不再依赖一次 SELECT-not-found 删除源包。

## 必须防止的竞争

- 仅 `SELECT Version` 返回不存在，不能证明失败的 COMMIT 不会稍后成功；当前安装 defer 的“未查到就删”需要收敛。DB 不确定时保留私有对象，交给受保护回收。
- 文件 mtime/超时不能证明写进程已死。安装必须从快照写入之前到 Queue 结果确定一直持有该版本的 OS 文件锁；暂停中的安装仍被锁保护。
- 对未见 DB 记录的孤儿，GC 在数据库以同一 version 主键插入失败墓碑（ON CONFLICT DO NOTHING），再锁定/读取记录。唯一主键竞争会等待未决 Queue 提交/回滚；不允许先删文件再解决提交歧义。墓碑不能激活、不能创建 grant，旧 UUID 不能随后 Queue。

## 当前实现

1. `LocalStore.BeginSource` 在 owner-hash/version 中建立有界 0600 `.source.lock`，内容为版本/真实账户 ID/格式；检验 hash 与目录、普通文件及私有路径。独立版本 OS 锁跨 Put 和 DB Queue 持有，不长期持有全局 quota 锁。
2. 正常未调用 Queue 的失败和 Queue 成功明确返回另一版本的幂等请求，可精确删该临时 source 并释放空目录。Queue 错误/提交歧义保留 receipt 和对象；不凭一次 SELECT 立即删。
3. 控制器 GC 仅扫描 receipt 跟踪的版本；旧未知文件/无 receipt 目录不擅自清理。默认至少 24 小时，限批/轮转游标/总时限；活安装拿不到锁则跳过。读取 receipt 后复核 owner hash 与安全 version ID，绝不接受外部路径。
4. Repository 回收判定通过主键墓碑屏障；当前 install、任何会话 pin、未终态 task、未释放 task/global lease、未来构建 deadline 任一存在即保留。为避免历史恢复竞争，当前保守保留包括软删除会话在内的所有 pin 引用；不自动删除 pin。仅完整无引用、所有生产者截止时间已过，才授权回收。
5. 真正删除时持有该 source OS 锁及跨进程 quota 锁；先校验全部目录项只含本模块已知普通对象/暂存/代际文件，再逐项精确移除，不递归删除账户目录。source receipt 最后关闭/移除，最后仅移除已空版本目录。部分失败留 receipt 便于重试。卸载不删历史会话产物（产物存储不在此目录）。
6. 延迟 prepared 写入仍受 task deadline/context、代际 Finalize 及 quota 锁保护；版本回收须确认无有效生产者，不移除活 token 的栅栏。源码安装 UUID 不可由客户端指定或复用。
7. 独立 worker 的低频 GC goroutine，与 5 秒 outbox/租约恢复分离；失败只告警，不阻断别人的构建投递。保持入口默认关闭与回退安全。

## 验证

- 写锁仍存活/另进程竞争、DB 错误/未知文件/坏 receipt 均 fail closed；另一账户、活 grant/pin/task/lease 不删。
- Windows store 测试和 Linux OS 锁回归；PG18 真实未决 Queue COMMIT/ROLLBACK 与墓碑主键竞争，验证不丢已提交快照且晚到 Queue 不能复活已回收 UUID。
- 只清理本次测试私有版本，记录实际字节及历史产物仍可下载；不触及市场源、共享镜像、其他服务或生产用户数据。

2026-12-09：Windows store 全包与 Linux store/repository/service/container 回归通过。私有 PG18 实测 GC 等待未决事务：COMMIT 后保留排队版本、ROLLBACK 后建立墓碑；迟到 Queue 不能复用该 UUID，未创建可执行授权。PG 测试容器已按精确标签移除。最终候选中的周期回收及真实故障矩阵仍未完成，生产未启用。
