# 知识摘要与问题生成模型配置调研

## 结论

- 文档摘要模型是知识库级字段 `knowledge_bases.summary_model_id`，没有文档级“摘要模型”覆盖；单文档只能通过 `summary_enabled` 决定是否生成摘要（`internal/types/knowledgebase.go:82-86`，`internal/types/knowledge_process.go:3-12`）。
- 问题生成模型位于 `question_generation_config.model_id`。有效选择顺序为：**文档上传覆盖的非空 model_id → 知识库 question_generation_config.model_id → summary_model_id**（`internal/application/service/knowledge_process_config.go:86-96,296-307`）。
- 两类异步任务的 payload 都不保存模型 ID；worker 执行时重新读取知识库。因此任务排队后修改知识库模型，尚未执行的任务通常会使用新模型；只有文档元数据中显式保存的问题模型覆盖不受知识库切换影响（`internal/types/task.go:343-400`，`internal/application/service/knowledge_process.go:1525-1536,2068-2083`）。

## 数据库与类型

PostgreSQL 中 `summary_model_id` 是 `VARCHAR(64) NOT NULL`，问题配置是 `JSONB`；SQLite 分别为 `VARCHAR(64)` 与 `TEXT`（`migrations/versioned/000000_init.up.sql:81`，`migrations/versioned/000001_agent.up.sql:179-180`，`migrations/sqlite/000000_init.up.sql:61,67`）。问题配置还包含 `enabled`、每块问题数 `question_count`（1–10）和 `custom_instructions`（`internal/types/knowledgebase.go:745-756`）。模型 ID 指向 `models.id`；生成模型应为 `KnowledgeQA` 类型（`internal/types/model.go:14-22,214-236`）。

## 创建、更新与前端

- `POST /api/v1/knowledge-bases` 直接接收 `KnowledgeBase`，前端创建时提交 `summary_model_id` 和 `question_generation_config`（`internal/handler/knowledgebase.go:461-475,492-505`，`frontend/src/views/knowledge/KnowledgeBaseEditorModal.vue:1544-1572,1638-1653`）。
- 新建页会优先选择声明为默认的、否则第一个 active 的 `KnowledgeQA` 模型；摘要模型必填。问题生成前端初始为启用、3 个问题、模型留空（即继承摘要模型）（`frontend/src/utils/modelDefaults.ts:19-35`，`frontend/src/views/knowledge/KnowledgeBaseEditorModal.vue:912-920,1023-1027,1513-1517`）。高级设置允许另选/清空问题模型（`frontend/src/views/knowledge/settings/KBAdvancedSettings.vue:25-56`）。
- 编辑页最终调用 `PUT /api/v1/initialization/config/:kbId`，提交 `llmModelId` 和 `questionGeneration.modelId`（`frontend/src/views/knowledge/KnowledgeBaseEditorModal.vue:1815-1858`，`frontend/src/api/initialization/index.ts:107-172`）。该接口保留“未传”的旧问题模型，显式空字符串则恢复继承；首次启用且未传数量时默认 3，最大截断为 10（`internal/handler/question_generation_model.go:10-20`，`internal/handler/initialization.go:481-508`）。
- 显式问题模型会校验为当前空间可见、active 的 `KnowledgeQA` 模型；空值合法并表示继承（`internal/application/service/question_model.go:12-29`）。摘要模型的校验路径不完全一致：常规更新要求 `KnowledgeQA`，但创建接口未做同等校验，初始化更新接口只检查 ID 是否存在（`internal/application/service/knowledgebase.go:157-192,689-697`，`internal/handler/initialization.go:301-320`）。
- 上传确认页只覆盖摘要开关，以及问题生成的开关/数量/指令，不提供问题模型选择，所以 UI 上传默认继承知识库问题模型；后端 DTO 仍允许 API 调用方写入文档级 `model_id`（`frontend/src/views/knowledge/components/UploadConfirmDialog.vue:585-636,1326-1375`，`internal/types/knowledge_process.go:3-12`）。

## 实际异步执行

解析后，有文本块时默认生成摘要；问题生成还要求 `enabled=true` 且知识库需要 embedding 索引（`internal/application/service/knowledge_process_config.go:39-61`，`internal/application/service/knowledge_post_process.go:216-218`）。摘要 worker 用当前 `kb.SummaryModelID` 调用 `GetChatModel`；空 ID 会标记失败（`internal/application/service/knowledge_process.go:1525-1543,1665-1674`）。问题 worker按上述继承链解析模型，再取 embedding 模型将生成问题写入索引（`internal/application/service/knowledge_process.go:2399-2419`）。问题数非正数按 3，超过 10 按 10（`internal/application/service/knowledge_post_process.go:637-643`）。

## 预置模型、提示词与环境变量

`config/builtin_models.yaml` 当前声明 `builtin-llm-default` 为默认 `KnowledgeQA`，其名称、地址、密钥和 provider 来自 `LLM_MODEL_NAME`、`LLM_BASE_URL`、`LLM_API_KEY`、`LLM_PROVIDER`（`config/builtin_models.yaml:30-41`）。启动时可用 `BUILTIN_MODELS_CONFIG` 指定其他文件；未设置时读取该文件，缺失的 `${NAME}` 不会变为空，而会原样保留（`internal/types/builtin_models_config.go:47-67,95-99`）。这只建立/配置模型目录；真正绑定仍是知识库数据库字段，前端仅在创建时利用默认标记选中它。

本次工作区检查发现 `.env`、`.env.example`、`.env.lite.example` 以及当前 Codex 进程均未定义上述四个 `LLM_*` 变量，也未定义 `BUILTIN_MODELS_CONFIG`。因此，如果部署环境没有另外注入这些变量，而知识库又选中了 `builtin-llm-default`，模型配置会保留字面量占位符，摘要和问题调用会失败。需在实际容器内再次核对，不能仅凭仓库 `.env` 推断线上环境。

`conversation.generate_summary_prompt_id` 与 `generate_questions_prompt_id` 只选择提示模板，不选择模型；默认分别是 `default_summary`、`default_generate_questions`（`config/config.yaml:23-41`，`internal/config/config.go:1055-1060,1083-1088`）。`GENERATE_QUESTIONS_MAX_TOKENS` 只调整问题生成输出预算，默认 2048，同样不改变模型 ID（`internal/application/service/knowledge_process.go:2583-2603,2643-2653`）。
