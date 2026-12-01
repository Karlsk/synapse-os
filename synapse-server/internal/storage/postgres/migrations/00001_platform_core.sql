-- +goose Up

-- 1. [GLOBAL] 企业租户表（Java: JdbcCompanyStore.java:L21-L32, L60-L62）
CREATE TABLE company (
    id                VARCHAR(64)  PRIMARY KEY,
    name              VARCHAR(255) NOT NULL,
    enabled           BOOLEAN      NOT NULL DEFAULT TRUE,
    data_key_cipher   TEXT         NOT NULL DEFAULT '',
    max_users         INTEGER,
    max_running_tasks INTEGER,
    monthly_tokens    BIGINT,
    created_at        TIMESTAMPTZ  NOT NULL,
    updated_at        TIMESTAMPTZ  NOT NULL
);

-- 2. [GLOBAL][V1 新增] 服务端持久化登录会话表（替代 JVM 内存 HttpSession，服务重启不踢人）
CREATE TABLE user_session (
    id          VARCHAR(128) PRIMARY KEY,
    company_id  VARCHAR(64)  NOT NULL,
    user_id     VARCHAR(64)  NOT NULL,
    password_ok BOOLEAN      NOT NULL DEFAULT FALSE,
    expires_at  TIMESTAMPTZ  NOT NULL,
    created_at  TIMESTAMPTZ  NOT NULL,
    updated_at  TIMESTAMPTZ  NOT NULL
);
CREATE INDEX idx_user_session_expires ON user_session (expires_at);
CREATE INDEX idx_user_session_user    ON user_session (company_id, user_id);

-- 3. [TENANT] 预置用户账号表（Java: MysqlUserStore.java:L13-L31）
CREATE TABLE app_user (
    company_id           VARCHAR(64)  NOT NULL,
    id                   VARCHAR(64)  NOT NULL,
    username             VARCHAR(190) NOT NULL,
    display_name         VARCHAR(255) NOT NULL DEFAULT '',
    roles                VARCHAR(512) NOT NULL DEFAULT '',
    enabled              BOOLEAN      NOT NULL DEFAULT TRUE,
    password_hash        VARCHAR(255) NOT NULL DEFAULT '',
    phone                VARCHAR(32)  NOT NULL DEFAULT '',
    external_id          VARCHAR(255) NOT NULL DEFAULT '',
    source               VARCHAR(16)  NOT NULL,
    created_at           TIMESTAMPTZ  NOT NULL,
    updated_at           TIMESTAMPTZ  NOT NULL,
    must_change_password BOOLEAN      NOT NULL DEFAULT FALSE,
    PRIMARY KEY (company_id, id),
    CONSTRAINT uq_app_user_username UNIQUE (company_id, username)
);
CREATE INDEX idx_app_user_phone    ON app_user (company_id, phone) WHERE phone <> '';
CREATE INDEX idx_app_user_external ON app_user (company_id, external_id) WHERE external_id <> '';

-- 4. [TENANT] 汇报关系表（Java: MysqlOrgStore.java:L14-L20；username 列存储 app_user.id）
CREATE TABLE user_manager (
    company_id VARCHAR(64)  NOT NULL,
    username   VARCHAR(190) NOT NULL,
    manager    VARCHAR(190) NOT NULL,
    updated_at TIMESTAMPTZ  NOT NULL,
    PRIMARY KEY (company_id, username)
);

-- 5. [TENANT] 层级团队归属表（Java: MysqlOrgStore.java:L23-L29）
CREATE TABLE user_team (
    company_id VARCHAR(64)  NOT NULL,
    username   VARCHAR(190) NOT NULL,
    team_path  VARCHAR(514) NOT NULL,
    PRIMARY KEY (company_id, username, team_path)
);
CREATE INDEX idx_user_team_path ON user_team (company_id, team_path);

-- 6. [TENANT] 公司级扁平 KV 系统配置表（Java: MysqlSystemSettingStore.java:L12-L18）
CREATE TABLE system_setting (
    company_id    VARCHAR(64)   NOT NULL,
    setting_key   VARCHAR(128)  NOT NULL,
    setting_value VARCHAR(4096) NOT NULL DEFAULT '',
    updated_at    TIMESTAMPTZ   NOT NULL,
    PRIMARY KEY (company_id, setting_key)
);

-- +goose Down
DROP TABLE IF EXISTS system_setting;
DROP TABLE IF EXISTS user_team;
DROP TABLE IF EXISTS user_manager;
DROP TABLE IF EXISTS app_user;
DROP TABLE IF EXISTS user_session;
DROP TABLE IF EXISTS company;
