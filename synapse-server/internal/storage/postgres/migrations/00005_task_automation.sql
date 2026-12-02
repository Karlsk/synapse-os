-- +goose Up

-- 33. [TENANT] 异步任务主表（Java: MysqlTaskStore.java:L13-L36, L50；V1 移除 tier，保留 NUMERIC(16,6)）
CREATE TABLE task (
    company_id    VARCHAR(64)    NOT NULL,
    id            VARCHAR(64)    NOT NULL,
    title         VARCHAR(512)   NOT NULL,
    brief         TEXT           NOT NULL DEFAULT '',
    source        VARCHAR(16)    NOT NULL, -- WEB_CHAT | TASK_FORM | AUTOMATION | INBOX
    repo          VARCHAR(512)   NOT NULL DEFAULT '',
    branch        VARCHAR(255)   NOT NULL DEFAULT '',
    flow          VARCHAR(32)    NOT NULL DEFAULT 'general', -- coding | general | complex
    status        VARCHAR(32)    NOT NULL, -- 8 态状态机
    progress      INTEGER        NOT NULL DEFAULT 0,
    spend         NUMERIC(16,6)  NOT NULL DEFAULT 0,
    model         VARCHAR(128)   NOT NULL DEFAULT '',
    agent_type    VARCHAR(32)    NOT NULL DEFAULT 'CLAUDE',
    workspace_dir VARCHAR(1024)  NOT NULL DEFAULT '',
    created_by    VARCHAR(255)   NOT NULL DEFAULT '',
    error         TEXT           NOT NULL DEFAULT '',
    created_at    TIMESTAMPTZ    NOT NULL,
    started_at    TIMESTAMPTZ,
    finished_at   TIMESTAMPTZ,
    updated_at    TIMESTAMPTZ    NOT NULL,
    PRIMARY KEY (company_id, id)
);
CREATE INDEX idx_task_created ON task (company_id, created_at DESC);
CREATE INDEX idx_task_status  ON task (company_id, status);

-- 34. [TENANT] 任务结构化阶段表（Java: MysqlTaskPhaseStore.java:L12-L18；PG17 原生 JSONB）
CREATE TABLE task_phase (
    company_id  VARCHAR(64) NOT NULL,
    task_id     VARCHAR(64) NOT NULL,
    phases_json JSONB       NOT NULL DEFAULT '[]'::jsonb,
    updated_at  TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (company_id, task_id)
);

-- 35. [TENANT] 任务崩溃恢复运行态表（Java: MysqlTaskRunStateStore.java:L13-L21）
CREATE TABLE task_run_state (
    company_id       VARCHAR(64) NOT NULL,
    task_id          VARCHAR(64) NOT NULL,
    agent_session_id VARCHAR(64) NOT NULL DEFAULT '',
    failure_count    INTEGER     NOT NULL DEFAULT 0,
    attempt_count    INTEGER     NOT NULL DEFAULT 0,
    updated_at       TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (company_id, task_id)
);

-- 36. [TENANT] 任务来源 Agent 关联表（Java: MysqlTaskAgentStore.java:L12-L21, L27）
CREATE TABLE task_agent (
    company_id VARCHAR(64) NOT NULL,
    task_id    VARCHAR(64) NOT NULL,
    agent_id   VARCHAR(64) NOT NULL,
    session_id VARCHAR(64) NOT NULL DEFAULT '',
    message_id VARCHAR(64) NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (company_id, task_id)
);
CREATE INDEX idx_task_agent_agent ON task_agent (company_id, agent_id, created_at DESC);

-- 37. [TENANT] 任务子任务与追问接续图谱表（Java: JdbcTaskLinkStore.java:L16-L25）
CREATE TABLE task_link (
    company_id     VARCHAR(64) NOT NULL,
    task_id        VARCHAR(64) NOT NULL,
    parent_id      VARCHAR(64) NOT NULL DEFAULT '',
    continues_from VARCHAR(64) NOT NULL DEFAULT '',
    created_at     TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (company_id, task_id)
);
CREATE INDEX idx_task_link_parent ON task_link (company_id, parent_id) WHERE parent_id <> '';
CREATE INDEX idx_task_link_from   ON task_link (company_id, continues_from) WHERE continues_from <> '';

-- 38. [TENANT] 任务主题标签表（Java: JdbcTaskTagStore.java:L17-L23；换行分隔）
CREATE TABLE task_tag (
    company_id VARCHAR(64) NOT NULL,
    task_id    VARCHAR(64) NOT NULL,
    tags       TEXT        NOT NULL DEFAULT '',
    updated_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (company_id, task_id)
);

-- 39. [TENANT] 定时/Webhook 自动化定义表（Java: MysqlAutomationStore.java:L13-L35；V1 移除 tier）
CREATE TABLE automation (
    company_id     VARCHAR(64)  NOT NULL,
    id             VARCHAR(64)  NOT NULL,
    name           VARCHAR(255) NOT NULL,
    prompt         TEXT         NOT NULL,
    type           VARCHAR(16)  NOT NULL, -- RECURRING | ONCE | API
    cron           VARCHAR(128) NOT NULL DEFAULT '',
    run_at         TIMESTAMPTZ,
    timezone       VARCHAR(64)  NOT NULL DEFAULT 'Asia/Shanghai',
    model          VARCHAR(128) NOT NULL DEFAULT '',
    overlap_policy VARCHAR(16)  NOT NULL DEFAULT 'SKIP', -- SKIP | PARALLEL
    enabled        BOOLEAN      NOT NULL DEFAULT TRUE,
    source         VARCHAR(16)  NOT NULL DEFAULT 'manual', -- manual | chat
    owner          VARCHAR(255) NOT NULL DEFAULT '',
    api_token_hash VARCHAR(128) NOT NULL DEFAULT '',
    next_run_at    TIMESTAMPTZ,
    last_run_at    TIMESTAMPTZ,
    last_task_id   VARCHAR(64)  NOT NULL DEFAULT '',
    created_at     TIMESTAMPTZ  NOT NULL,
    updated_at     TIMESTAMPTZ  NOT NULL,
    PRIMARY KEY (company_id, id)
);
CREATE INDEX idx_automation_next ON automation (company_id, next_run_at) WHERE enabled = TRUE AND next_run_at IS NOT NULL;

-- 40. [TENANT] 自动化触发历史表（Java: MysqlAutomationStore.java:L38-L48）
CREATE TABLE automation_run (
    company_id     VARCHAR(64)  NOT NULL,
    id             VARCHAR(64)  NOT NULL,
    automation_id  VARCHAR(64)  NOT NULL,
    trigger_kind   VARCHAR(16)  NOT NULL, -- schedule | api | manual
    task_id        VARCHAR(64)  NOT NULL DEFAULT '',
    skipped_reason VARCHAR(512) NOT NULL DEFAULT '',
    fired_at       TIMESTAMPTZ  NOT NULL,
    PRIMARY KEY (company_id, id)
);
CREATE INDEX idx_automation_run_auto ON automation_run (company_id, automation_id, fired_at DESC);
CREATE INDEX idx_automation_run_task ON automation_run (company_id, task_id) WHERE task_id <> '';

-- +goose Down
DROP TABLE IF EXISTS automation_run;
DROP TABLE IF EXISTS automation;
DROP TABLE IF EXISTS task_tag;
DROP TABLE IF EXISTS task_link;
DROP TABLE IF EXISTS task_agent;
DROP TABLE IF EXISTS task_run_state;
DROP TABLE IF EXISTS task_phase;
DROP TABLE IF EXISTS task;
