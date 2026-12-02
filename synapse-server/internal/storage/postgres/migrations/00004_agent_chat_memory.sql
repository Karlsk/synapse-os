-- +goose Up

-- 24. [TENANT] 智能体表（Java: MysqlAgentStore.java:L16-L32；V1 彻底移除 character_key 与 tier）
CREATE TABLE agent (
    company_id VARCHAR(64)  NOT NULL,
    id         VARCHAR(64)  NOT NULL,
    name       VARCHAR(255) NOT NULL,
    avatar     VARCHAR(32)  NOT NULL DEFAULT '',
    persona    TEXT         NOT NULL DEFAULT '',
    model      VARCHAR(128) NOT NULL DEFAULT '',
    status     VARCHAR(32)  NOT NULL, -- ACTIVE | DELETED
    owner      VARCHAR(255) NOT NULL DEFAULT '',
    kind       VARCHAR(16)  NOT NULL DEFAULT 'STANDARD', -- STANDARD | SUPER
    managed_by VARCHAR(64)  NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ  NOT NULL,
    updated_at TIMESTAMPTZ  NOT NULL,
    PRIMARY KEY (company_id, id)
);
CREATE INDEX idx_agent_updated ON agent (company_id, updated_at DESC);

-- 25. [TENANT] Agent 协作者表（Java: MysqlAgentMemberStore.java:L11-L21）
CREATE TABLE agent_member (
    company_id VARCHAR(64)  NOT NULL,
    agent_id   VARCHAR(64)  NOT NULL,
    username   VARCHAR(128) NOT NULL,
    added_by   VARCHAR(128) NOT NULL DEFAULT '',
    active     BOOLEAN      NOT NULL DEFAULT TRUE,
    created_at TIMESTAMPTZ  NOT NULL,
    updated_at TIMESTAMPTZ  NOT NULL,
    PRIMARY KEY (company_id, agent_id, username)
);
CREATE INDEX idx_agent_member_user ON agent_member (company_id, username) WHERE active = TRUE;

-- 26. [TENANT] Agent 协作邀请确认卡表（Java: MysqlAgentInviteStore.java:L11-L24）
CREATE TABLE agent_invite (
    company_id VARCHAR(64)   NOT NULL,
    id         VARCHAR(64)   NOT NULL,
    agent_id   VARCHAR(64)   NOT NULL,
    owner      VARCHAR(190)  NOT NULL,
    usernames  VARCHAR(2048) NOT NULL, -- 逗号分隔
    session_id VARCHAR(64)   NOT NULL DEFAULT '',
    message_id VARCHAR(64)   NOT NULL DEFAULT '',
    status     VARCHAR(16)   NOT NULL, -- PENDING | CONFIRMED | CANCELLED
    created_at TIMESTAMPTZ   NOT NULL,
    updated_at TIMESTAMPTZ   NOT NULL,
    PRIMARY KEY (company_id, id)
);
CREATE INDEX idx_agent_invite_agent ON agent_invite (company_id, agent_id, created_at DESC);

-- 27. [TENANT] Agent 上下级汇报树（Java: JdbcAgentParentStore.java:L16-L22）
CREATE TABLE agent_parent (
    company_id VARCHAR(64) NOT NULL,
    agent_id   VARCHAR(64) NOT NULL,
    parent_id  VARCHAR(64) NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (company_id, agent_id)
);

-- 28. [TENANT] Agent 长期记忆与会话健康状态表（Java: MysqlAgentMemoryStateStore.java:L13-L23, L32, L37）
CREATE TABLE agent_memory (
    company_id       VARCHAR(64)  NOT NULL,
    agent_id         VARCHAR(64)  NOT NULL,
    owner            VARCHAR(255) NOT NULL DEFAULT '',
    summarized_until TIMESTAMPTZ,
    last_model       VARCHAR(128) NOT NULL DEFAULT '',
    session_failures INTEGER      NOT NULL DEFAULT 0,
    memory           TEXT         NOT NULL DEFAULT '',
    updated_at       TIMESTAMPTZ  NOT NULL,
    PRIMARY KEY (company_id, agent_id)
);

-- 29. [TENANT] Agent 运行日志表（Java: MysqlAgentLogStore.java:L12-L24；V1 统一落 PG17，去 ClickHouse）
CREATE TABLE agent_log (
    company_id VARCHAR(64)   NOT NULL,
    id         VARCHAR(64)   NOT NULL,
    agent_id   VARCHAR(64)   NOT NULL,
    owner      VARCHAR(255)  NOT NULL DEFAULT '',
    at_time    TIMESTAMPTZ   NOT NULL,
    level      VARCHAR(8)    NOT NULL, -- info | warn | error
    category   VARCHAR(16)   NOT NULL, -- session | turn | memory | superagent | settings
    summary    VARCHAR(1024) NOT NULL,
    detail     TEXT          NOT NULL DEFAULT '',
    PRIMARY KEY (company_id, id)
);
CREATE INDEX idx_agent_log_agent_at ON agent_log (company_id, agent_id, at_time DESC);
CREATE INDEX idx_agent_log_at       ON agent_log (company_id, at_time);

-- 30. [TENANT] 对话会话表（Java: MysqlChatStore.java:L18-L34, L79）
CREATE TABLE chat_session (
    company_id       VARCHAR(64)   NOT NULL,
    id               VARCHAR(64)   NOT NULL,
    title            VARCHAR(255)  NOT NULL DEFAULT '',
    agent_type       VARCHAR(32)   NOT NULL,
    agent_session_id VARCHAR(64)   NOT NULL DEFAULT '',
    workspace_dir    VARCHAR(1024) NOT NULL DEFAULT '',
    agent_id         VARCHAR(64)   NOT NULL DEFAULT '',
    status           VARCHAR(32)   NOT NULL, -- ACTIVE | CLOSED | DELETED
    created_at       TIMESTAMPTZ   NOT NULL,
    updated_at       TIMESTAMPTZ   NOT NULL,
    model            VARCHAR(128)  NOT NULL DEFAULT '',
    reason           VARCHAR(32)   NOT NULL DEFAULT '',
    cli_restarts     INTEGER       NOT NULL DEFAULT 0,
    PRIMARY KEY (company_id, id)
);
CREATE INDEX idx_chat_session_updated ON chat_session (company_id, updated_at DESC);
CREATE INDEX idx_chat_session_agent   ON chat_session (company_id, agent_id, updated_at DESC) WHERE agent_id <> '';

-- 31. [TENANT] 对话与任务消息表（Java: MysqlChatStore.java:L37-L46 + ALTER author）
CREATE TABLE chat_message (
    company_id VARCHAR(64)  NOT NULL,
    id         VARCHAR(64)  NOT NULL,
    session_id VARCHAR(64)  NOT NULL, -- chat_session.id 或 task.id
    role       VARCHAR(16)  NOT NULL, -- USER | ASSISTANT | SYSTEM
    content    TEXT         NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ  NOT NULL,
    author     VARCHAR(128) NOT NULL DEFAULT '',
    PRIMARY KEY (company_id, id)
);
CREATE INDEX idx_chat_message_session ON chat_message (company_id, session_id, created_at);

-- 32. [TENANT][V1 修复] 执行流事件表（Java: MysqlChatStore.java:L49-L58；补齐 BIGSERIAL 物理主键）
CREATE TABLE agent_event (
    id         BIGSERIAL   NOT NULL,
    company_id VARCHAR(64) NOT NULL,
    session_id VARCHAR(64) NOT NULL, -- chat_session.id 或 task.id
    message_id VARCHAR(64) NOT NULL DEFAULT '',
    seq        BIGINT      NOT NULL,
    type       VARCHAR(32) NOT NULL,
    payload    TEXT        NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (company_id, id)
);
CREATE INDEX idx_agent_event_session ON agent_event (company_id, session_id, created_at, seq, id);

-- +goose Down
DROP TABLE IF EXISTS agent_event;
DROP TABLE IF EXISTS chat_message;
DROP TABLE IF EXISTS chat_session;
DROP TABLE IF EXISTS agent_log;
DROP TABLE IF EXISTS agent_memory;
DROP TABLE IF EXISTS agent_parent;
DROP TABLE IF EXISTS agent_invite;
DROP TABLE IF EXISTS agent_member;
DROP TABLE IF EXISTS agent;
