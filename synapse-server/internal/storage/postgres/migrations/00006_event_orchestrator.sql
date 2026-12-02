-- +goose Up

-- 41. [TENANT] 个人 SuperAgent 状态与计划表（Java: MysqlSuperAgentStateStore.java:L13-L24；V1 移除 tracked_json，plan_json 升 JSONB）
CREATE TABLE superagent_state (
    company_id      VARCHAR(64)  NOT NULL,
    owner           VARCHAR(255) NOT NULL,
    agent_id        VARCHAR(64)  NOT NULL,
    processed_until TIMESTAMPTZ,
    plan_id         VARCHAR(64)  NOT NULL DEFAULT '',
    plan_status     VARCHAR(16)  NOT NULL DEFAULT '', -- '' | proposed | approved
    plan_json       JSONB,
    updated_at      TIMESTAMPTZ  NOT NULL,
    PRIMARY KEY (company_id, owner)
);

-- 42. [TENANT] SuperAgent 委派工作台账表（Java: MysqlSuperAgentWorkStore.java:L13-L29, L51）
CREATE TABLE superagent_work (
    company_id  VARCHAR(64)  NOT NULL,
    task_id     VARCHAR(64)  NOT NULL,
    owner       VARCHAR(255) NOT NULL,
    plan_id     VARCHAR(64)  NOT NULL DEFAULT '',
    title       VARCHAR(512) NOT NULL,
    member_id   VARCHAR(64)  NOT NULL DEFAULT '',
    member_name VARCHAR(255) NOT NULL DEFAULT '',
    status      VARCHAR(32)  NOT NULL, -- running | needs_confirmation | done | error | stopped | deleted
    summary     TEXT         NOT NULL DEFAULT '',
    assigned_at TIMESTAMPTZ  NOT NULL,
    finished_at TIMESTAMPTZ,
    updated_at  TIMESTAMPTZ  NOT NULL,
    message_id  VARCHAR(64)  NOT NULL DEFAULT '',
    PRIMARY KEY (company_id, task_id)
);
CREATE INDEX idx_superagent_work_owner ON superagent_work (company_id, owner, assigned_at DESC);

-- 43. [TENANT] SuperAgent 工作状态时间线表（Java: MysqlSuperAgentWorkStore.java:L32-L42）
CREATE TABLE superagent_work_event (
    company_id VARCHAR(64)  NOT NULL,
    id         VARCHAR(64)  NOT NULL,
    task_id    VARCHAR(64)  NOT NULL,
    owner      VARCHAR(255) NOT NULL,
    kind       VARCHAR(32)  NOT NULL, -- assigned | needs_confirmation | replied | done | error | stopped | deleted
    detail     TEXT         NOT NULL DEFAULT '',
    at_time    TIMESTAMPTZ  NOT NULL,
    PRIMARY KEY (company_id, id)
);
CREATE INDEX idx_superagent_work_event_task ON superagent_work_event (company_id, task_id, at_time);

-- 44. [TENANT] IM 收件箱入站消息表（Java: MysqlInboxStore.java:L16-L41, L92）
CREATE TABLE inbox_event (
    company_id    VARCHAR(64)  NOT NULL,
    id            VARCHAR(64)  NOT NULL, -- source + external_id 确定性去重 ID
    owner         VARCHAR(128) NOT NULL,
    source        VARCHAR(32)  NOT NULL, -- feishu | dingtalk
    external_id   VARCHAR(255) NOT NULL,
    chat_id       VARCHAR(128) NOT NULL DEFAULT '',
    chat_name     VARCHAR(255) NOT NULL DEFAULT '',
    chat_type     VARCHAR(16)  NOT NULL DEFAULT '', -- p2p | group
    thread_id     VARCHAR(128) NOT NULL DEFAULT '',
    sender_id     VARCHAR(128) NOT NULL DEFAULT '',
    sender_name   VARCHAR(255) NOT NULL DEFAULT '',
    text          TEXT         NOT NULL DEFAULT '',
    mentions_me   BOOLEAN      NOT NULL DEFAULT FALSE,
    raw           TEXT         NOT NULL DEFAULT '',
    priority      VARCHAR(16)  NOT NULL, -- P0 | P1 | P2 | IGNORE
    triage_reason VARCHAR(255) NOT NULL DEFAULT '',
    processed     BOOLEAN      NOT NULL DEFAULT FALSE,
    handling      VARCHAR(16)  NOT NULL DEFAULT '',
    occurred_at   TIMESTAMPTZ,
    received_at   TIMESTAMPTZ  NOT NULL,
    updated_at    TIMESTAMPTZ  NOT NULL,
    PRIMARY KEY (company_id, id)
);
CREATE INDEX idx_inbox_event_pending  ON inbox_event (company_id, owner, priority, processed, received_at);
CREATE INDEX idx_inbox_event_received ON inbox_event (company_id, received_at);

-- 45. [TENANT] 收件箱提炼待办表（Java: MysqlInboxStore.java:L44-L60）
CREATE TABLE inbox_todo (
    company_id VARCHAR(64)  NOT NULL,
    id         VARCHAR(64)  NOT NULL,
    owner      VARCHAR(128) NOT NULL,
    title      VARCHAR(500) NOT NULL,
    detail     TEXT         NOT NULL DEFAULT '',
    requester  VARCHAR(255) NOT NULL DEFAULT '',
    due        VARCHAR(128) NOT NULL DEFAULT '',
    event_ids  TEXT         NOT NULL DEFAULT '',
    source     VARCHAR(255) NOT NULL DEFAULT '',
    status     VARCHAR(16)  NOT NULL, -- OPEN | TASKED | DONE | DISMISSED
    task_id    VARCHAR(64)  NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ  NOT NULL,
    updated_at TIMESTAMPTZ  NOT NULL,
    PRIMARY KEY (company_id, id)
);
CREATE INDEX idx_inbox_todo_owner ON inbox_todo (company_id, owner, created_at DESC);

-- 46. [TENANT] 员工 IM 身份绑定与简报排期表
-- Java: MysqlInboxStore.java:L63-L84, AbstractJdbcInboxStore.java:L120-L125；
-- V1 彻底移除 5 个废弃空列（secret_cipher/vip_names/urgent_keywords/status/last_error）+ 历史列 secretary_agent_id（见 SecretaryCleanup.java）
CREATE TABLE event_source (
    company_id        VARCHAR(64)  NOT NULL,
    owner             VARCHAR(128) NOT NULL,
    type              VARCHAR(32)  NOT NULL, -- feishu | dingtalk
    app_id            VARCHAR(128) NOT NULL DEFAULT '',
    enabled           BOOLEAN      NOT NULL DEFAULT TRUE,
    owner_external_id VARCHAR(128) NOT NULL DEFAULT '',
    bind_code         VARCHAR(32)  NOT NULL DEFAULT '',
    digest_time       VARCHAR(8)   NOT NULL DEFAULT '09:00',
    timezone          VARCHAR(64)  NOT NULL DEFAULT 'Asia/Shanghai',
    last_digest_date  VARCHAR(16)  NOT NULL DEFAULT '',
    last_hourly_at    TIMESTAMPTZ,
    created_at        TIMESTAMPTZ  NOT NULL,
    updated_at        TIMESTAMPTZ  NOT NULL,
    PRIMARY KEY (company_id, owner, type)
);

-- 47. [TENANT] 用户待办首页通知表（Java: MysqlNoticeStore.java:L11-L28）
CREATE TABLE notice (
    company_id VARCHAR(64)  NOT NULL,
    id         VARCHAR(64)  NOT NULL,
    owner      VARCHAR(128) NOT NULL,
    notice_key VARCHAR(200) NOT NULL,
    kind       VARCHAR(16)  NOT NULL, -- CONFIRM | ACTION | DONE | NOTICE | TRACK
    state      VARCHAR(16)  NOT NULL, -- OPEN | DONE | IGNORED
    title      VARCHAR(500) NOT NULL,
    body       TEXT         NOT NULL DEFAULT '',
    actor      VARCHAR(255) NOT NULL DEFAULT '',
    link_type  VARCHAR(32)  NOT NULL DEFAULT '',
    link_id    VARCHAR(128) NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ  NOT NULL,
    updated_at TIMESTAMPTZ  NOT NULL,
    PRIMARY KEY (company_id, id),
    CONSTRAINT uq_notice_owner_key UNIQUE (company_id, owner, notice_key)
);
CREATE INDEX idx_notice_owner ON notice (company_id, owner, updated_at DESC);

-- +goose Down
DROP TABLE IF EXISTS notice;
DROP TABLE IF EXISTS event_source;
DROP TABLE IF EXISTS inbox_todo;
DROP TABLE IF EXISTS inbox_event;
DROP TABLE IF EXISTS superagent_work_event;
DROP TABLE IF EXISTS superagent_work;
DROP TABLE IF EXISTS superagent_state;
