-- +goose Up

-- 7. [TENANT] MCP 连接器定义表（Java: MysqlConnectorStore.java:L13-L27）
CREATE TABLE connector (
    company_id  VARCHAR(64)   NOT NULL,
    id          VARCHAR(64)   NOT NULL,
    name        VARCHAR(255)  NOT NULL,
    description VARCHAR(1024) NOT NULL DEFAULT '',
    kind        VARCHAR(16)   NOT NULL,
    auth_method VARCHAR(32)   NOT NULL,
    enabled     BOOLEAN       NOT NULL DEFAULT TRUE,
    transport   VARCHAR(16)   NOT NULL,
    endpoint    VARCHAR(2048) NOT NULL DEFAULT '',
    token_env   VARCHAR(128)  NOT NULL DEFAULT '',
    created_at  TIMESTAMPTZ   NOT NULL,
    updated_at  TIMESTAMPTZ   NOT NULL,
    PRIMARY KEY (company_id, id)
);

-- 8. [TENANT] 连接器加密凭证表（Java: MysqlConnectorCredentialStore.java:L13-L23, L33）
CREATE TABLE connector_credential (
    company_id     VARCHAR(64)   NOT NULL,
    connector_id   VARCHAR(64)   NOT NULL,
    owner          VARCHAR(128)  NOT NULL,
    secret_cipher  VARCHAR(4096) NOT NULL,
    account_label  VARCHAR(255)  NOT NULL DEFAULT '',
    updated_at     TIMESTAMPTZ   NOT NULL,
    refresh_cipher VARCHAR(4096) NOT NULL DEFAULT '',
    expires_at     TIMESTAMPTZ,
    PRIMARY KEY (company_id, connector_id, owner)
);

-- 9. [TENANT] 模型供应商 CLI 状态与模型目录表（Java: MysqlModelProviderStore.java:L13-L30, L48；models_json 升 JSONB）
CREATE TABLE model_provider (
    company_id        VARCHAR(64)   NOT NULL,
    id                VARCHAR(64)   NOT NULL,
    provider_key      VARCHAR(64)   NOT NULL,
    installed         BOOLEAN       NOT NULL DEFAULT FALSE,
    can_infer         BOOLEAN       NOT NULL DEFAULT FALSE,
    current_version   VARCHAR(64)   NOT NULL DEFAULT '',
    latest_version    VARCHAR(64)   NOT NULL DEFAULT '',
    status            VARCHAR(32)   NOT NULL,
    last_checked_at   TIMESTAMPTZ,
    models_json       JSONB,
    models_error      VARCHAR(1024) NOT NULL DEFAULT '',
    models_checked_at TIMESTAMPTZ,
    created_at        TIMESTAMPTZ   NOT NULL,
    updated_at        TIMESTAMPTZ   NOT NULL,
    PRIMARY KEY (company_id, id),
    CONSTRAINT uq_model_provider_key UNIQUE (company_id, provider_key)
);

-- 10. [TENANT] 供应商多密钥容灾池表（Java: MysqlProviderCredentialStore.java:L10-L30, L37）
CREATE TABLE provider_credential (
    company_id   VARCHAR(64)   NOT NULL,
    id           VARCHAR(64)   NOT NULL,
    provider_key VARCHAR(32)   NOT NULL,
    label        VARCHAR(100)  NOT NULL,
    base_url     VARCHAR(512)  NOT NULL DEFAULT '',
    key_cipher   TEXT          NOT NULL,
    bearer       BOOLEAN       NOT NULL DEFAULT FALSE,
    priority     INTEGER       NOT NULL DEFAULT 0,
    enabled      BOOLEAN       NOT NULL DEFAULT TRUE,
    status       VARCHAR(16)   NOT NULL DEFAULT 'unknown',
    last_error   VARCHAR(1000) NOT NULL DEFAULT '',
    checked_at   TIMESTAMPTZ,
    deleted      BOOLEAN       NOT NULL DEFAULT FALSE,
    created_at   TIMESTAMPTZ   NOT NULL,
    updated_at   TIMESTAMPTZ   NOT NULL,
    source       VARCHAR(16)   NOT NULL DEFAULT 'console',
    key_hash     VARCHAR(64)   NOT NULL DEFAULT '',
    PRIMARY KEY (company_id, id)
);
CREATE INDEX idx_provider_credential_lookup ON provider_credential (company_id, provider_key, deleted, priority);

-- +goose Down
DROP TABLE IF EXISTS provider_credential;
DROP TABLE IF EXISTS model_provider;
DROP TABLE IF EXISTS connector_credential;
DROP TABLE IF EXISTS connector;
