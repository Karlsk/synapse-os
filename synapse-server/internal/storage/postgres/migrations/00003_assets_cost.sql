-- +goose Up

-- 11. [TENANT] 协作项目表（Java: MysqlProjectStore.java:L12-L23）
CREATE TABLE project (
    company_id  VARCHAR(64)  NOT NULL,
    id          VARCHAR(64)  NOT NULL,
    name        VARCHAR(255) NOT NULL,
    description TEXT         NOT NULL DEFAULT '',
    owner       VARCHAR(128) NOT NULL,
    status      VARCHAR(16)  NOT NULL, -- ACTIVE | ARCHIVED
    created_at  TIMESTAMPTZ  NOT NULL,
    updated_at  TIMESTAMPTZ  NOT NULL,
    archived_at TIMESTAMPTZ,
    PRIMARY KEY (company_id, id)
);
CREATE INDEX idx_project_updated ON project (company_id, updated_at DESC);

-- 12. [TENANT] 项目成员表（Java: MysqlProjectStore.java:L25-L35）
CREATE TABLE project_member (
    company_id VARCHAR(64)  NOT NULL,
    project_id VARCHAR(64)  NOT NULL,
    username   VARCHAR(128) NOT NULL,
    added_by   VARCHAR(128) NOT NULL DEFAULT '',
    active     BOOLEAN      NOT NULL DEFAULT TRUE,
    created_at TIMESTAMPTZ  NOT NULL,
    updated_at TIMESTAMPTZ  NOT NULL,
    PRIMARY KEY (company_id, project_id, username)
);
CREATE INDEX idx_project_member_user ON project_member (company_id, username) WHERE active = TRUE;

-- 13. [TENANT] 项目资源归属表（Java: MysqlProjectItemStore.java:L10-L18）
CREATE TABLE project_item (
    company_id VARCHAR(64) NOT NULL,
    kind       VARCHAR(16) NOT NULL, -- AGENT | TASK | FILE
    item_id    VARCHAR(64) NOT NULL,
    project_id VARCHAR(64) NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (company_id, kind, item_id)
);
CREATE INDEX idx_project_item_project ON project_item (company_id, project_id, kind);

-- 14. [TENANT] 工作文件索引表（Java: MysqlWorkFileStore.java:L10-L32, L48）
CREATE TABLE work_file (
    company_id VARCHAR(64)   NOT NULL,
    id         VARCHAR(64)   NOT NULL,
    name       VARCHAR(255)  NOT NULL,
    kind       VARCHAR(16)   NOT NULL, -- document | image | video | link | other
    mime_type  VARCHAR(128)  NOT NULL DEFAULT '',
    size       BIGINT        NOT NULL DEFAULT 0,
    storage    VARCHAR(32)   NOT NULL, -- internal | link | <channel>
    location   VARCHAR(1024) NOT NULL DEFAULT '',
    owner      VARCHAR(128)  NOT NULL,
    agent_id   VARCHAR(64)   NOT NULL DEFAULT '',
    task_id    VARCHAR(64)   NOT NULL DEFAULT '',
    origin     VARCHAR(16)   NOT NULL, -- chat | task | delivery | upload
    deleted    BOOLEAN       NOT NULL DEFAULT FALSE,
    created_at TIMESTAMPTZ   NOT NULL,
    updated_at TIMESTAMPTZ   NOT NULL,
    tags       VARCHAR(512)  NOT NULL DEFAULT '', -- 换行分隔
    tag_state  VARCHAR(8)    NOT NULL DEFAULT '', -- '' | agent | auto | user
    PRIMARY KEY (company_id, id)
);
CREATE INDEX idx_work_file_owner ON work_file (company_id, owner, deleted, updated_at DESC);
CREATE INDEX idx_work_file_agent ON work_file (company_id, agent_id, deleted, updated_at DESC) WHERE agent_id <> '';
CREATE INDEX idx_work_file_task  ON work_file (company_id, task_id) WHERE task_id <> '';

-- 15. [TENANT] 文件与对话回复溯源表（Java: MysqlWorkFileStore.java:L34-L41）
CREATE TABLE work_file_ref (
    company_id VARCHAR(64) NOT NULL,
    file_id    VARCHAR(64) NOT NULL,
    session_id VARCHAR(64) NOT NULL DEFAULT '',
    message_id VARCHAR(64) NOT NULL,
    created_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (company_id, file_id, message_id)
);

-- 16. [TENANT] 个人文件虚拟目录表（Java: MysqlFileFolderStore.java:L14-L25）
CREATE TABLE file_folder (
    company_id VARCHAR(64)  NOT NULL,
    id         VARCHAR(64)  NOT NULL,
    owner      VARCHAR(190) NOT NULL,
    name       VARCHAR(255) NOT NULL,
    parent_id  VARCHAR(64)  NOT NULL DEFAULT '',
    deleted    BOOLEAN      NOT NULL DEFAULT FALSE,
    created_at TIMESTAMPTZ  NOT NULL,
    updated_at TIMESTAMPTZ  NOT NULL,
    PRIMARY KEY (company_id, id)
);
CREATE INDEX idx_file_folder_owner ON file_folder (company_id, owner, deleted);

-- 17. [TENANT] 个人文件目录放置表（Java: MysqlFileFolderStore.java:L27-L35）
CREATE TABLE file_placement (
    company_id VARCHAR(64)  NOT NULL,
    owner      VARCHAR(190) NOT NULL,
    file_id    VARCHAR(64)  NOT NULL,
    folder_id  VARCHAR(64)  NOT NULL DEFAULT '',
    placed_by  VARCHAR(16)  NOT NULL, -- user | agent | auto
    updated_at TIMESTAMPTZ  NOT NULL,
    PRIMARY KEY (company_id, owner, file_id)
);

-- 18. [TENANT] 可复用技能库表（Java: MysqlSkillStore.java:L13-L28, L46）
CREATE TABLE skill (
    company_id  VARCHAR(64)   NOT NULL,
    id          VARCHAR(64)   NOT NULL,
    name        VARCHAR(255)  NOT NULL,
    description VARCHAR(1024) NOT NULL DEFAULT '',
    category    VARCHAR(64)   NOT NULL DEFAULT '',
    content     TEXT          NOT NULL DEFAULT '',
    space       VARCHAR(512)  NOT NULL DEFAULT '', -- personal:<uid> | team:<path> | company
    enabled     BOOLEAN       NOT NULL DEFAULT TRUE,
    deleted     BOOLEAN       NOT NULL DEFAULT FALSE,
    created_by  VARCHAR(128)  NOT NULL DEFAULT '',
    updated_by  VARCHAR(128)  NOT NULL DEFAULT '',
    created_at  TIMESTAMPTZ   NOT NULL,
    updated_at  TIMESTAMPTZ   NOT NULL,
    PRIMARY KEY (company_id, id)
);

-- 19. [TENANT] Agent/任务技能绑定表（Java: MysqlSkillStore.java:L31-L38）
CREATE TABLE skill_binding (
    company_id VARCHAR(64) NOT NULL,
    owner_type VARCHAR(16) NOT NULL, -- agent | task
    owner_id   VARCHAR(64) NOT NULL,
    skill_ids  TEXT        NOT NULL DEFAULT '', -- 逗号分隔有序 UUID
    updated_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (company_id, owner_type, owner_id)
);

-- 20. [TENANT] 技能删除确认卡表（Java: MysqlSkillDeletionStore.java:L11-L25）
CREATE TABLE skill_deletion (
    company_id VARCHAR(64)  NOT NULL,
    id         VARCHAR(64)  NOT NULL,
    skill_id   VARCHAR(64)  NOT NULL,
    skill_name VARCHAR(255) NOT NULL DEFAULT '',
    agent_id   VARCHAR(64)  NOT NULL DEFAULT '',
    requester  VARCHAR(190) NOT NULL,
    session_id VARCHAR(64)  NOT NULL DEFAULT '',
    message_id VARCHAR(64)  NOT NULL DEFAULT '',
    status     VARCHAR(16)  NOT NULL, -- PENDING | CONFIRMED | CANCELLED
    created_at TIMESTAMPTZ  NOT NULL,
    updated_at TIMESTAMPTZ  NOT NULL,
    PRIMARY KEY (company_id, id)
);
CREATE INDEX idx_skill_deletion_agent ON skill_deletion (company_id, agent_id, created_at DESC);

-- 21. [TENANT] 任务模型路由决策审计表（Java: JdbcTaskModelChoiceStore.java:L15-L29；成本路由模块直写）
CREATE TABLE task_model_choice (
    company_id VARCHAR(64)  NOT NULL,
    task_id    VARCHAR(64)  NOT NULL,
    seq        INTEGER      NOT NULL,
    decided_by VARCHAR(16)  NOT NULL, -- judge | user | fallback | escalation | default | fixed
    difficulty VARCHAR(16)  NOT NULL DEFAULT '',
    tier       VARCHAR(16)  NOT NULL DEFAULT '',
    model      VARCHAR(128) NOT NULL DEFAULT '',
    cli        VARCHAR(32)  NOT NULL DEFAULT '',
    judge      VARCHAR(128) NOT NULL DEFAULT '',
    candidates TEXT         NOT NULL DEFAULT '',
    reasoning  TEXT         NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ  NOT NULL,
    PRIMARY KEY (company_id, task_id, seq)
);

-- 22. [TENANT] Token 五维用量与费用账单表（Java: JdbcUsageStore.java:L18-L41；V1 金额统一 NUMERIC(16,6)，去 ClickHouse）
CREATE TABLE token_usage (
    company_id     VARCHAR(64)   NOT NULL,
    id             VARCHAR(64)   NOT NULL,
    at             TIMESTAMPTZ   NOT NULL,
    user_name      VARCHAR(128)  NOT NULL DEFAULT '',
    source         VARCHAR(32)   NOT NULL,
    agent_id       VARCHAR(64)   NOT NULL DEFAULT '',
    task_id        VARCHAR(64)   NOT NULL DEFAULT '',
    session_id     VARCHAR(64)   NOT NULL DEFAULT '',
    cli            VARCHAR(32)   NOT NULL DEFAULT '',
    model          VARCHAR(128)  NOT NULL DEFAULT '',
    input_tokens   BIGINT        NOT NULL DEFAULT 0,
    cache_read     BIGINT        NOT NULL DEFAULT 0,
    cache_write    BIGINT        NOT NULL DEFAULT 0,
    cache_write_1h BIGINT        NOT NULL DEFAULT 0,
    output_tokens  BIGINT        NOT NULL DEFAULT 0,
    reasoning      BIGINT        NOT NULL DEFAULT 0,
    cost_usd       NUMERIC(16,6),
    cli_cost_usd   NUMERIC(16,6),
    PRIMARY KEY (company_id, id)
);
CREATE INDEX idx_token_usage_task    ON token_usage (company_id, task_id) WHERE task_id <> '';
CREATE INDEX idx_token_usage_user_at ON token_usage (company_id, user_name, at);
CREATE INDEX idx_token_usage_at      ON token_usage (company_id, at);

-- 23. [TENANT] 回合 7 阶段耗时与工具耗时表（Java: MysqlTurnTimingStore.java:L11-L29；tools 升 PG17 JSONB）
CREATE TABLE turn_timing (
    company_id  VARCHAR(64) NOT NULL,
    message_id  VARCHAR(64) NOT NULL,
    session_id  VARCHAR(64) NOT NULL,
    label       VARCHAR(32) NOT NULL DEFAULT '',
    started_at  TIMESTAMPTZ NOT NULL,
    finished_at TIMESTAMPTZ NOT NULL,
    prep_ms     BIGINT      NOT NULL,
    startup_ms  BIGINT      NOT NULL,
    model_ms    BIGINT      NOT NULL,
    tools_ms    BIGINT      NOT NULL,
    output_ms   BIGINT      NOT NULL,
    retry_ms    BIGINT      NOT NULL,
    save_ms     BIGINT      NOT NULL,
    attempts    INTEGER     NOT NULL,
    tools       JSONB       NOT NULL DEFAULT '[]'::jsonb,
    PRIMARY KEY (company_id, message_id)
);
CREATE INDEX idx_turn_timing_session ON turn_timing (company_id, session_id, started_at);

-- +goose Down
DROP TABLE IF EXISTS turn_timing;
DROP TABLE IF EXISTS token_usage;
DROP TABLE IF EXISTS task_model_choice;
DROP TABLE IF EXISTS skill_deletion;
DROP TABLE IF EXISTS skill_binding;
DROP TABLE IF EXISTS skill;
DROP TABLE IF EXISTS file_placement;
DROP TABLE IF EXISTS file_folder;
DROP TABLE IF EXISTS work_file_ref;
DROP TABLE IF EXISTS work_file;
DROP TABLE IF EXISTS project_item;
DROP TABLE IF EXISTS project_member;
DROP TABLE IF EXISTS project;
