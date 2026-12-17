---
name: agri-research-toolbox
description: "Orchestrate the Agri Research Toolbox MCP server (`agri-research-toolbox`) to run 100 deterministic agricultural research statistics, publication-grade 300 DPI plotting, agro-meteorology, irrigation/NPK fertilization, greenhouse diagnostics, and spatial/remote-sensing analyses on user CSV/Excel files or built-in samples. Supports async FIFO job queues, user-scoped analysis history, and real-time progress notifications. Strictly pure agronomy."
version: "1.3.0"
---

# 农业科研工具箱（Agri Research Toolbox）协同技能

使用本技能将农业科研统计分析、农学论文出图、农业气象水肥计算与田块空间插值统一路由至云端 `agri-research-toolbox` MCP 服务（服务地址：`https://api.sumfen.com/mlgrowth/mcp/`），避免手算统计指标或编写脆弱的临时脚本。

## 核心规则（不可违背）

1. **严禁手算统计值**：绝不口算或编造 `F`、`p`、显著性字母（`a/b/c`）、`R²`、`RMSE`、`ET0`、`GDD`、`VPD`、`NPK` 或 `LOO-CV` 结果，必须调用 `agri-research-toolbox` MCP 实算并如实引用返回数值。
2. **必须完整展示图表与可点击链接（最高优先级）**：
   - `agri-research-toolbox` 返回的 `downloads` 字段通常为**相对路径**（形如 `/mlgrowth/api/reports/tool-xxx/xxx.png?exp=...&sig=...`），**公网域名固定为 `https://api.sumfen.com`**。
   - 凡是以 `/` 开头的 `downloads` 路径，**必须拼接为 `https://api.sumfen.com` + 原始路径**（若已包含 `http://` 或 `https://` 则保持原样），且**必须原样保留完整的 `?exp=...&sig=...` 签名参数**，严禁截断或修改签名（缺失签名会返回 403）。
   - 必须在回复正文中用 Markdown 图片语法 `![图表标题](完整PNG链接)` **直接内嵌展示 `chart_png`**，并将 `downloads` 中的全部文件输出为**可点击的 Markdown 超链接 `[文件说明](完整链接)`**。**严禁只输出裸文件名或反引号代码（如 `` `pca_agri_biplot.png` ``）**。
3. **严禁在本地沙箱拉取、查目录或重绘 MCP 产物**：
   - 返回的 `server_files` / `local_files`（如 `/storage/toolbox/reports/...`）是远程 MCP 服务器内部磁盘路径，WeKnora 本地沙箱中并不存在，且本地沙箱无外网权限。
   - MCP 成功返回结果后，**严禁**在沙箱中执行 `ls /storage/toolbox/...`、`curl`/`wget` 下载、`pip install` 安装绘图库，更**严禁**用本地 Python 手写算法或手绘 SVG 替代 MCP 的 300 DPI 产物，也**无需**手动把报告重写到沙箱 `/workspace/output/`（WeKnora 后端会自动将同源远程产物归档进当前会话与「产物」库）。
4. **渐进式发现（适配 100 工具）**：先用 `list_agri_tools(category, keyword)` 检索最匹配的单个 `tool_no`，再用 `get_agri_tool_schema(tool_no)` 查看该工具的精确参数与默认值，不要一次性拉取全部工具定义。
5. **严禁盲猜用户表头 & 正确传参**：用户粘贴数据或在 WeKnora 中上传了 CSV/TSV/Excel 文件时，由于远程 MCP 无法直接访问 WeKnora 沙箱路径（如 `/workspace/...`），请先读取/转换为 CSV 文本后通过 `inline_csv=...` 传给 `inspect_data_table` 获取 `upload_id` 与精确列名后再映射参数（只有串联同一远程 MCP 的上一步输出时，才将上一步的 `local_files["result_csv"]` 传给下一步的 `file_path`）。
6. **大数据集异步排队**：常规规模可直接调用 `run_agri_tool`；数据量较大或多工具批处理时，优先使用 `submit_agri_tool_job` 异步入队，再通过 `get_agri_tool_job(trace_id, wait_seconds=60)` 异步等待进度通知与最终结果（超时不会丢失后台任务，可再次调用续等）。
7. **纯农学边界**：专注田间试验统计、多指标评价寻优、农学论文绘图、作物生长生理、农业气象、土壤物理水盐、节水灌溉水肥、设施温室、遥感田块空间与植保测产碳足迹；不承接基因组/GWAS/宏基因组等生信任务。

## 标准 5 步执行流程

```text
Step 1: 检索工具   -> list_agri_tools(category, keyword) 锁定目标 tool_no
Step 2: 读取参数   -> get_agri_tool_schema(tool_no) 核对必填字段、枚举值与默认设置
Step 3: 识别数据   -> 用户有数据：将粘贴文本或附件内容转为 CSV 文本，调用 inspect_data_table(inline_csv=...) 获取 upload_id 与列名
                     用户无数据：直接调用 run_agri_tool(tool_no) 使用内置真实农学样例演示，或先用 get_agri_tool_sample(tool_no) 预览格式
Step 4: 入队实算   -> 标准分析：run_agri_tool(tool_no, input_data={...}, wait_timeout_s=120)
                     大数据集：submit_agri_tool_job(...) -> get_agri_tool_job(trace_id, wait_seconds=60)
Step 5: 可视化交付 -> 展示 KPI、论文级结论、核心统计表，拼接 https://api.sumfen.com 内嵌展示 PNG 图表并附上所有可点击下载/预览链接
```

## 可用 MCP 接口（`agri-research-toolbox` · 9 个元工具）

| MCP 工具 | 用途 | 关键参数 |
| :--- | :--- | :--- |
| `list_agri_tools` | 按分类或关键词检索 100 个纯农学工具 | `category`, `keyword` |
| `get_agri_tool_schema` | 查询单个工具的参数结构、公式说明与默认样例列 | `tool_no` |
| `get_agri_tool_sample` | 预览内置真实农学样例数据前 N 行 | `tool_no`, `max_rows` |
| `inspect_data_table` | 解析用户 CSV/TSV 文本并返回 `upload_id` 与列类型（WeKnora 中优先传 `inline_csv`） | `inline_csv`, `file_path` |
| `submit_agri_tool_job` | 非阻塞异步入队，立即返回 `trace_id` 与排队位次 | `tool_no`, `input_data`, `inline_csv`, `file_path` |
| `get_agri_tool_job` | 查询任务状态/结果，或事件驱动异步等待进度通知 | `trace_id`, `wait_seconds` |
| `cancel_agri_tool_job` | 取消排队中的任务 | `trace_id` |
| `run_agri_tool` | 走统一异步队列执行并等待完成（支持 `async_mode=true`） | `tool_no`, `input_data`, `inline_csv`, `async_mode`, `wait_timeout_s` |
| `list_recent_tool_runs` | 查询当前用户的历史分析记录与队列状态 | `tool_no`, `status`, `limit` |

## 10 大纯农学领域速查（100 个工具）

1. **田间试验统计（10）**：RCBD 方差分析与多重比较（`rcbd_anova_lsd`）、裂区方差分析（`split_plot_anova`）、非参数 Kruskal-Dunn（`kruskal_dunn_test`）、相关性热图（`correlation_matrix_heatmap`）、PCA 双标图（`pca_agri_biplot`）、田间随机区组排布（`field_design_randomizer`）、通径分析（`path_analysis_yield`）、样本量功效（`field_power_sample_size`）、拉丁方/条区方差、AMMI/GGE 多点稳定性。
2. **多指标评价与寻优（10）**：熵权 TOPSIS（`entropy_topsis_eval`）、模糊隶属函数（`fuzzy_membership_eval`）、灰色关联（`grey_relational_analysis`）、水肥响应面 RSM（`rsm_water_fertilizer_opt`）、3414 肥效、正交极差方差、边际产投经济寻优、农田 Meta 分析森林图、RDA 冗余排序、重复测量 ANOVA。
3. **农学论文绘图（10）**：显著性箱线图（`boxplot_significance`）、双向聚类热图（`cluster_heatmap_agri`）、1:1 实测-预测散点图（`scatter_regression_r2`）、生育期双轴动态图（`growth_stage_dual_axis`）、分组柱状字母图（`grouped_bar_significance`）、土壤剖面图、农学雷达图、器官干物质堆叠图、Taylor 泰勒图、物质流桑基图。
4. **作物生长与生理（10）**：Logistic/Gompertz 生长、Richards 灌浆、种子发芽活力、光响应曲线、FvCB A-Ci、CGR/RGR/NAR、临界氮稀释 NNI、PAM 叶绿素荧光、逆境生理生化换算、Beer-Lambert 消光与 RUE。
5. **农业气象与气候（10）**：有效积温 GDD（`gdd_accumulated_temp`）、FAO-56 Penman-Monteith ET0（`penman_monteith_et0`）、气象质控插补（`meteo_gap_imputation`）、SPI/SPEI 干旱指数、MK/Sen 趋势检验、初终霜冻、极端天气胁迫、果树需冷量、辐射估算、P-III 水文频率。
6. **土壤物理与水盐（10）**：USDA 质地三角、Saxton-Rawls 水力参数、van Genuchten 水分特征曲线、SAR 碱化淋洗、土壤三相比、团聚体 MWD/分形维数、等质量碳储量 ESM、入渗模型、PCA-MDS 土壤质量 SQI、改进内梅罗肥力 IFI。
7. **节水灌溉与水肥（10）**：测土平衡施肥（`npk_fertilizer_balance`）、作物灌溉排程、农田水分平衡 WUE、氮肥利用率 NUE、A/B 罐防沉淀配肥、灌水均匀度 CU/DU/CV、有机肥替代、EU-NEP 氮淋洗、Cate-Nelson 临界值、Jensen 水分生产函数。
8. **设施温室工程（10）**：温室 VPD 诊断（`vpd_greenhouse_calc`）、补光 DLI、供暖热负荷、CO₂ 增施、湿帘风机选型、水培 NNLS 离子配方、设施次生盐渍化八大离子、微气候适宜度热图、Baille 蒸腾与脉冲滴灌、冬至采光几何。
9. **遥感与田块空间（10）**：多光谱植被指数批量（`spectral_vi_batch`）、田块 IDW 插值（`field_idw_heatmap`）、物候提取、热红外 CWSI、高光谱红边与包络线去除、半方差与克里金插值、无人机 RGB 植被指数、模糊 C 均值变量管理分区 MZA、分类混淆矩阵与 McNemar、二维波段组合 R² 热点图。
10. **植保测产与碳足迹（10）**：病害 AUDPC 流行模型、毒力 EC50 Probit、害虫积温世代、实产折标测产、IPCC 2019 碳足迹 LCA、农田能量平衡 EUE、投入产出 BCR、间套作 LER 竞争指数、杂草重要值多样性、农产品品质分级。

## 典型串联工作流与边界处理

- **气象数据先质控再算 ET0 / GDD**：遇到缺失日期、`Tmin > Tmax` 或 `RH > 100%` 时，先运行 `meteo_gap_imputation`，再将返回结果中的 `local_files["result_csv"]` 直接传给 `gdd_accumulated_temp` 或 `penman_monteith_et0` 的 `file_path`（同属云端 MCP 服务器内部路径，可直接串联）。
- **偏态/病害百分数数据**：优先选用 `kruskal_dunn_test` 或 `boxplot_significance`（`stat_method="auto"`）。
- **田间试验论文全套**：`rcbd_anova_lsd` / `split_plot_anova` -> `boxplot_significance` + `correlation_matrix_heatmap` + `pca_agri_biplot`。
- **测土配方到变量分区**：`npk_fertilizer_balance` -> `field_idw_heatmap` / 克里金与 MZA 分区。

## 结果呈现规范（必须严格遵守 · 对齐科学报告完整结构）

每次工具执行成功后，按以下 **6 段完整科研报告结构** 直接在对话中呈现（让用户无需跳转 HTML 即可在对话中完整审阅核心指标、论文结论、高清图表与全部统计表；切勿跳表、切勿省略图表、切勿把链接写成纯文件名）：

### 0. 报告头部与元信息
- 使用二级标题输出 `tool_name`，并在其下方给出一行元信息：
  `任务编号：<trace_id> ｜ 数据来源：<data_source> ｜ 完成时间：<finished_at>`

### 1. 核心指标总览（KPI）
- 将返回的全部 `kpis`（通常为 4 项）以规范 Markdown 表格完整列出（列：`核心指标` ｜ `数值` ｜ `说明`），如实保留单位与 `note`。

### 2. 一、核心分析结论（可直接用于论文结果描述）
- 使用 Markdown 引用块（`>`）**逐条完整输出**返回的 `conclusions`，如实保留所有统计值、显著性水平与排序结论，可供《作物学报》/《农业工程学报》/SCI 论文直接参考。

### 3. 二、300 DPI 论文级高清图表
- 将 `downloads.chart_png`（若无则用 `downloads.chart_svg`）转换为完整 URL（若以 `/` 开头则拼接 `https://api.sumfen.com`，若已是 `https://` 开头则直接使用），**原样保留 `?exp=...&sig=...` 签名参数**，使用 Markdown 图片语法直接内嵌展示：
  ```markdown
  ![<图表中文标题>](https://api.sumfen.com/mlgrowth/api/reports/<trace_id>/<filename>.png?exp=<exp>&sig=<sig>)
  ```
- 在图表下方紧跟 2–3 句简洁专业的农学读图要点（严格基于本次返回的 `kpis`、`conclusions` 与 `tables` 实算数值，严禁编造未返回的统计量）。

### 4. 三、详细统计与计算结果表（逐表完整呈现）
- **必须逐一渲染 `tables` 返回的每一张表**（不要跳过任何子表），保留原表的 `title`、全部列名、数值精度与多重比较字母（`a/b/c`）。
- 若单表超过 20 行或 `truncated` 为 `true`，展示前 20 行并在表尾注明：“共 N 行，完整数据请查看下方 Excel / CSV 产物”。

### 5. 四、统计方法与参数说明
- 依据已查询的 `get_agri_tool_schema` 算法说明与本次实际传入参数，简明列出所用方法、显著性水平/关键配置与数据来源（只陈述已知事实，不编造未返回的公式细节），并注明“本结果由农业科研工具箱确定性计算引擎实算生成”。

### 6. 五、在线科学报告与文件下载
- 将 `downloads` 中返回的全部产物按相同域名规则转为完整 HTTPS URL（保留完整 `?exp=...&sig=...`），逐项输出为可点击 Markdown 超链接（禁止仅输出文件名）：
  ```markdown
  ### 报告预览与文件下载
  - **完整科学报告（在线预览）**：[查看 HTML 交互报告](<完整 report_html URL>)
  - **论文级高清图（300 DPI PNG）**：[下载 PNG 图表](<完整 chart_png URL>)
  - **可编辑矢量图（SVG）**：[下载 SVG 矢量图](<完整 chart_svg URL>)
  - **多工作表完整结果（Excel）**：[下载 Excel 报告 (.xlsx)](<完整 result_xlsx URL>)
  - **结果数据表（UTF-8 CSV）**：[下载 CSV 数据 (.csv)](<完整 result_csv URL>)
  ```
  （按实际 `downloads` 中存在的键逐项输出；如工具产出其他键，也按相同规则以可点击链接列出。）

