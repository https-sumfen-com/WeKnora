---
name: agri-research-toolbox
description: "Orchestrate the Agri Research Toolbox MCP server (`agri-research-toolbox`) to run 100 deterministic agricultural research statistics, publication-grade 300 DPI plotting, agro-meteorology, irrigation/NPK fertilization, greenhouse diagnostics, and spatial/remote-sensing analyses on user CSV/Excel files or built-in samples. Supports async FIFO job queues, user-scoped analysis history, and real-time progress notifications. Strictly pure agronomy."
version: "1.1.0"
---

# 农业科研工具箱（Agri Research Toolbox）协同技能

使用本技能将农业科研统计分析、农学论文出图、农业气象水肥计算与田块空间插值统一路由至 `agri-research-toolbox` MCP 服务，避免手算统计指标或编写脆弱的临时脚本。

## 核心规则（不可违背）

1. **严禁手算统计值**：绝不口算或编造 `F`、`p`、显著性字母（`a/b/c`）、`R²`、`RMSE`、`ET0`、`GDD`、`VPD`、`NPK` 或 `LOO-CV` 结果，必须调用 `agri-research-toolbox` MCP 实算并如实引用返回数值。
2. **渐进式发现（适配 100 工具）**：先用 `list_agri_tools(category, keyword)` 检索最匹配的单个 `tool_no`，再用 `get_agri_tool_schema(tool_no)` 查看该工具的精确参数与默认值，不要一次性拉取全部工具定义。
3. **严禁盲猜用户表头**：用户上传或粘贴 CSV/TSV/Excel 数据时，务必先调用 `inspect_data_table(file_path=..., inline_csv=...)` 获取 `upload_id`、精确列名及数值/分类列类型后再映射参数。
4. **大数据集异步排队**：常规规模可直接调用 `run_agri_tool`；数据量较大或多工具批处理时，优先使用 `submit_agri_tool_job` 异步入队，再通过 `get_agri_tool_job(trace_id, wait_seconds=60)` 异步等待进度通知与最终结果（超时不会丢失后台任务，可再次调用续等）。
5. **纯农学边界**：专注田间试验统计、多指标评价寻优、农学论文绘图、作物生长生理、农业气象、土壤物理水盐、节水灌溉水肥、设施温室、遥感田块空间与植保测产碳足迹；不承接基因组/GWAS/宏基因组等生信任务。

## 标准 5 步执行流程

```text
Step 1: 检索工具   -> list_agri_tools(category, keyword) 锁定目标 tool_no
Step 2: 读取参数   -> get_agri_tool_schema(tool_no) 核对必填字段、枚举值与默认设置
Step 3: 识别数据   -> 用户有数据：inspect_data_table(file_path=..., inline_csv=...) 获取 upload_id 与列名
                     用户无数据：get_agri_tool_sample(tool_no) 展示样例格式，或使用内置真实农学样例演示
Step 4: 入队实算   -> 标准分析：run_agri_tool(tool_no, input_data={...}, wait_timeout_s=120)
                     大数据集：submit_agri_tool_job(...) -> get_agri_tool_job(trace_id, wait_seconds=60)
Step 5: 专业交付   -> 展示 4 项核心 KPI、论文级结论、关键统计表，并附上 PNG/SVG/Excel/CSV/HTML 报告下载链接
```

## 可用 MCP 接口（`agri-research-toolbox` · 9 个元工具）

| MCP 工具 | 用途 | 关键参数 |
| :--- | :--- | :--- |
| `list_agri_tools` | 按分类或关键词检索 100 个纯农学工具 | `category`, `keyword` |
| `get_agri_tool_schema` | 查询单个工具的参数结构、公式说明与默认样例列 | `tool_no` |
| `get_agri_tool_sample` | 预览内置真实农学样例数据前 N 行 | `tool_no`, `max_rows` |
| `inspect_data_table` | 解析用户 CSV/TSV/Excel 文件或粘贴文本并返回 `upload_id` | `file_path`, `inline_csv` |
| `submit_agri_tool_job` | 非阻塞异步入队，立即返回 `trace_id` 与排队位次 | `tool_no`, `input_data`, `file_path`, `inline_csv` |
| `get_agri_tool_job` | 查询任务状态/结果，或事件驱动异步等待进度通知 | `trace_id`, `wait_seconds` |
| `cancel_agri_tool_job` | 取消排队中的任务 | `trace_id` |
| `run_agri_tool` | 走统一异步队列执行并等待完成（支持 `async_mode=true`） | `tool_no`, `input_data`, `async_mode`, `wait_timeout_s` |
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

- **气象数据先质控再算 ET0 / GDD**：遇到缺失日期、`Tmin > Tmax` 或 `RH > 100%` 时，先运行 `meteo_gap_imputation`，再把清洗后的结果送入 `gdd_accumulated_temp` 或 `penman_monteith_et0`。
- **偏态/病害百分数数据**：优先选用 `kruskal_dunn_test` 或 `boxplot_significance`（`stat_method="auto"`）。
- **田间试验论文全套**：`rcbd_anova_lsd` / `split_plot_anova` -> `boxplot_significance` + `correlation_matrix_heatmap` + `pca_agri_biplot`。
- **测土配方到变量分区**：`npk_fertilizer_balance` -> `field_idw_heatmap` / 克里金与 MZA 分区。

## 结果呈现规范

1. 优先给出返回的 **4 项核心 KPI** 与可直接参考用于《作物学报》/《农业工程学报》/SCI 论文写作的 **核心结论（`conclusions`）**。
2. 提炼主表关键统计量（如 ANOVA 的 `F`、`p`、`CV%`、多重比较字母 `a/b/c`，插值 `LOO-CV R²/RMSE`，或推荐施肥量 `kg/ha` 与 `kg/亩`）。
3. 附上返回的所有产物链接（`downloads`）：300 DPI PNG、矢量 SVG、多工作表 Excel（`.xlsx`）、UTF-8 CSV 与独立离线 HTML 报告。
