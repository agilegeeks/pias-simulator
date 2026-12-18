-- PIAS simulator core schema (M0-M3). All tables are generation-scoped; there are no
-- foreign keys across generations (spec section 10).
CREATE EXTENSION IF NOT EXISTS btree_gist;

CREATE TABLE generations (
    id            bigserial PRIMARY KEY,
    scenario      text        NOT NULL,
    status        text        NOT NULL CHECK (status IN ('building', 'active', 'retired')),
    seed          bigint      NOT NULL DEFAULT 0,
    created_at    timestamptz NOT NULL DEFAULT now(),
    activated_at  timestamptz,
    note          text
);
CREATE UNIQUE INDEX generations_one_active ON generations ((true)) WHERE status = 'active';

CREATE TABLE scenario_clock (
    generation_id bigint PRIMARY KEY REFERENCES generations (id),
    mode          text        NOT NULL CHECK (mode IN ('frozen', 'realtime')),
    sim_time      timestamptz NOT NULL,
    real_anchor   timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE reference_versions (
    generation_id bigint      NOT NULL REFERENCES generations (id),
    version       int         NOT NULL,
    reason        text        NOT NULL,
    created_at    timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (generation_id, version)
);

CREATE TABLE providers (
    generation_id   bigint NOT NULL REFERENCES generations (id),
    id              text   NOT NULL,
    uic             text   NOT NULL,
    name            text   NOT NULL,
    insurance_house text   NOT NULL,
    PRIMARY KEY (generation_id, id),
    UNIQUE (generation_id, uic)
);

CREATE TABLE principals (
    generation_id    bigint NOT NULL REFERENCES generations (id),
    id               text   NOT NULL,
    provider_id      text   NOT NULL,
    username         text   NOT NULL,
    password_hash    text   NOT NULL,
    cert_fingerprint text   NOT NULL,
    permissions      text[] NOT NULL,
    PRIMARY KEY (generation_id, id),
    UNIQUE (generation_id, username),
    FOREIGN KEY (generation_id, provider_id) REFERENCES providers (generation_id, id)
);

CREATE TABLE sessions (
    token_digest     bytea       PRIMARY KEY,
    generation_id    bigint      NOT NULL REFERENCES generations (id),
    principal_id     text        NOT NULL,
    provider_id      text        NOT NULL,
    cert_fingerprint text        NOT NULL,
    data_version     int         NOT NULL,
    created_sim      timestamptz NOT NULL,
    expires_sim      timestamptz NOT NULL,
    created_real     timestamptz NOT NULL DEFAULT now(),
    invalidated      boolean     NOT NULL DEFAULT false,
    FOREIGN KEY (generation_id, principal_id) REFERENCES principals (generation_id, id)
);
CREATE INDEX sessions_gen ON sessions (generation_id, expires_sim);

CREATE TABLE contracts (
    generation_id  bigint    NOT NULL REFERENCES generations (id),
    id             text      NOT NULL,
    provider_id    text      NOT NULL,
    category       text      NOT NULL,
    contract_date  date      NOT NULL,
    valid_during   daterange NOT NULL,
    org_unit_code  text      NOT NULL,
    PRIMARY KEY (generation_id, id),
    UNIQUE (generation_id, id, provider_id),
    FOREIGN KEY (generation_id, provider_id) REFERENCES providers (generation_id, id)
);

CREATE TABLE physicians (
    generation_id bigint NOT NULL REFERENCES generations (id),
    stencil       text   NOT NULL,
    first_name    text   NOT NULL,
    last_name     text   NOT NULL,
    PRIMARY KEY (generation_id, stencil)
);

CREATE TABLE contract_physicians (
    id            bigserial PRIMARY KEY,
    generation_id bigint    NOT NULL,
    contract_id   text      NOT NULL,
    provider_id   text      NOT NULL,
    stencil       text      NOT NULL,
    valid_during  daterange NOT NULL,
    FOREIGN KEY (generation_id, contract_id, provider_id) REFERENCES contracts (generation_id, id, provider_id),
    FOREIGN KEY (generation_id, stencil) REFERENCES physicians (generation_id, stencil),
    EXCLUDE USING gist (generation_id WITH =, contract_id WITH =, stencil WITH =, valid_during WITH &&)
);

CREATE TABLE persons (
    generation_id bigint   NOT NULL REFERENCES generations (id),
    alias         text     NOT NULL,
    pid           text,
    cid           text,
    first_name    text     NOT NULL,
    last_name     text     NOT NULL,
    birth_date    date     NOT NULL,
    gender        smallint NOT NULL,
    deceased_on   date,
    PRIMARY KEY (generation_id, alias),
    UNIQUE (generation_id, pid),
    UNIQUE (generation_id, cid),
    CHECK (pid IS NULL OR pid ~ '^[0-9]{13}$'),
    CHECK (cid IS NULL OR cid ~ '^[0-9]{20}$')
);

CREATE TABLE insurance_periods (
    id              bigserial PRIMARY KEY,
    generation_id   bigint    NOT NULL,
    alias           text      NOT NULL,
    period          daterange NOT NULL,
    created_version int       NOT NULL DEFAULT 1,
    FOREIGN KEY (generation_id, alias) REFERENCES persons (generation_id, alias),
    EXCLUDE USING gist (generation_id WITH =, alias WITH =, period WITH &&)
);

CREATE TABLE person_categories (
    id              bigserial PRIMARY KEY,
    generation_id   bigint    NOT NULL,
    alias           text      NOT NULL,
    code            text      NOT NULL,
    period          daterange NOT NULL,
    created_version int       NOT NULL DEFAULT 1,
    FOREIGN KEY (generation_id, alias) REFERENCES persons (generation_id, alias)
);

CREATE TABLE enrollments (
    id            bigserial PRIMARY KEY,
    generation_id bigint    NOT NULL,
    alias         text      NOT NULL,
    contract_id   text      NOT NULL,
    provider_id   text      NOT NULL,
    stencil       text      NOT NULL,
    period        daterange NOT NULL,
    FOREIGN KEY (generation_id, alias) REFERENCES persons (generation_id, alias),
    FOREIGN KEY (generation_id, contract_id, provider_id) REFERENCES contracts (generation_id, id, provider_id),
    FOREIGN KEY (generation_id, stencil) REFERENCES physicians (generation_id, stencil),
    EXCLUDE USING gist (generation_id WITH =, alias WITH =, contract_id WITH =, period WITH &&)
);
CREATE INDEX enrollments_lookup ON enrollments (generation_id, provider_id, contract_id, stencil);

CREATE TABLE catalogue_versions (
    generation_id bigint      NOT NULL REFERENCES generations (id),
    id            int         NOT NULL,
    category      text        NOT NULL,
    issue_date    timestamptz NOT NULL,
    published_at  timestamptz,
    PRIMARY KEY (generation_id, id),
    UNIQUE (generation_id, category, issue_date)
);

CREATE TABLE catalogue_items (
    id            bigserial PRIMARY KEY,
    generation_id bigint    NOT NULL,
    version_id    int       NOT NULL,
    item_type     text      NOT NULL,
    context       text      NOT NULL DEFAULT 'MF',
    code          text      NOT NULL,
    name          text      NOT NULL,
    description   text,
    attrs         jsonb     NOT NULL DEFAULT '{}',
    period        daterange NOT NULL,
    FOREIGN KEY (generation_id, version_id) REFERENCES catalogue_versions (generation_id, id)
);
CREATE INDEX catalogue_items_lookup ON catalogue_items (generation_id, version_id, item_type, code);

CREATE TABLE service_packages (
    id            bigserial PRIMARY KEY,
    generation_id bigint    NOT NULL,
    version_id    int       NOT NULL,
    service_code  text      NOT NULL,
    pack_code     text      NOT NULL,
    period        daterange NOT NULL,
    FOREIGN KEY (generation_id, version_id) REFERENCES catalogue_versions (generation_id, id)
);
CREATE INDEX service_packages_lookup ON service_packages (generation_id, version_id, service_code);

CREATE TABLE rule_sets (
    version   text PRIMARY KEY,
    sha256    text        NOT NULL,
    source    jsonb       NOT NULL,
    loaded_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE validation_runs (
    id            uuid        PRIMARY KEY,
    generation_id bigint      NOT NULL REFERENCES generations (id),
    provider_id   text        NOT NULL,
    trace_id      text        NOT NULL,
    route         text        NOT NULL,
    state         int         NOT NULL,
    ref_version   int         NOT NULL,
    rule_version  text        NOT NULL,
    created_sim   timestamptz NOT NULL,
    created_real  timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE validation_findings (
    id          bigserial PRIMARY KEY,
    run_id      uuid    NOT NULL REFERENCES validation_runs (id),
    ord         int     NOT NULL,
    rule_id     text    NOT NULL,
    severity    text    NOT NULL,
    source      text    NOT NULL,
    source_ref  text    NOT NULL,
    entity_path text    NOT NULL,
    app_id      text    NOT NULL,
    local_code  text    NOT NULL,
    message     text    NOT NULL
);

CREATE TABLE reports (
    id                 uuid        PRIMARY KEY,
    generation_id      bigint      NOT NULL,
    provider_id        text        NOT NULL,
    file_name          text        NOT NULL,
    report_type        text        NOT NULL,
    contract_id        text        NOT NULL,
    app_id             text        NOT NULL,
    xml_sha256         bytea       NOT NULL,
    zip_sha256         bytea       NOT NULL,
    xml_size           int         NOT NULL,
    period_from        date        NOT NULL,
    period_to          date        NOT NULL,
    snapshot           jsonb       NOT NULL,
    ref_version        int         NOT NULL,
    catalogue_version  int,
    rule_version       text        NOT NULL,
    result             text CHECK (result IN ('accepted', 'partial', 'rejected')),
    possible_duplicate boolean     NOT NULL DEFAULT false,
    ack_value          int         NOT NULL,
    received_sim       timestamptz NOT NULL,
    received_real      timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (generation_id, provider_id) REFERENCES providers (generation_id, id),
    FOREIGN KEY (generation_id, contract_id, provider_id) REFERENCES contracts (generation_id, id, provider_id),
    UNIQUE (generation_id, provider_id, file_name)
);
CREATE INDEX reports_hash ON reports (generation_id, provider_id, xml_sha256);
CREATE INDEX reports_listing ON reports (generation_id, provider_id, received_real, id);

CREATE TABLE report_jobs (
    id            bigserial   PRIMARY KEY,
    report_id     uuid        NOT NULL UNIQUE REFERENCES reports (id),
    generation_id bigint      NOT NULL,
    status        text        NOT NULL CHECK (status IN ('queued', 'processing', 'retry_wait', 'ready', 'failed')),
    cycle         int         NOT NULL DEFAULT 1,
    attempts      int         NOT NULL DEFAULT 0,
    due_at        timestamptz NOT NULL,
    lease_owner   text,
    lease_until   timestamptz,
    lease_version int         NOT NULL DEFAULT 0,
    last_error    text,
    created_real  timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX report_jobs_due ON report_jobs (due_at, id) WHERE status IN ('queued', 'retry_wait');
CREATE INDEX report_jobs_lease ON report_jobs (lease_until) WHERE status = 'processing';

CREATE TABLE report_attempts (
    id            bigserial   PRIMARY KEY,
    job_id        bigint      NOT NULL REFERENCES report_jobs (id),
    cycle         int         NOT NULL,
    attempt_no    int         NOT NULL,
    lease_version int         NOT NULL,
    worker_id     text        NOT NULL,
    started_real  timestamptz NOT NULL DEFAULT now(),
    finished_real timestamptz,
    outcome       text,
    error         text,
    retry_due_at  timestamptz
);
CREATE INDEX report_attempts_job ON report_attempts (job_id, id);

CREATE TABLE artifacts (
    id            uuid        PRIMARY KEY,
    generation_id bigint      NOT NULL REFERENCES generations (id),
    provider_id   text,
    kind          text        NOT NULL,
    sha256        bytea       NOT NULL,
    size_bytes    int         NOT NULL,
    content       bytea       NOT NULL,
    created_sim   timestamptz NOT NULL,
    created_real  timestamptz NOT NULL DEFAULT now(),
    meta          jsonb       NOT NULL DEFAULT '{}'
);

CREATE TABLE report_outcomes (
    report_id      uuid        PRIMARY KEY REFERENCES reports (id),
    result         text        NOT NULL CHECK (result IN ('accepted', 'partial', 'rejected')),
    artifact_id    uuid        NOT NULL REFERENCES artifacts (id),
    published_sim  timestamptz NOT NULL,
    published_real timestamptz NOT NULL DEFAULT now(),
    rule_version   text        NOT NULL,
    ref_version    int         NOT NULL
);

CREATE TABLE report_items (
    id          bigserial PRIMARY KEY,
    report_id   uuid    NOT NULL REFERENCES reports (id),
    path        text    NOT NULL,
    item_type   text    NOT NULL,
    app_id      text    NOT NULL,
    state       boolean NOT NULL,
    findings    jsonb   NOT NULL DEFAULT '[]'
);
CREATE INDEX report_items_report ON report_items (report_id, id);

CREATE TABLE download_grants (
    token_digest      bytea       PRIMARY KEY,
    generation_id     bigint      NOT NULL REFERENCES generations (id),
    provider_id       text        NOT NULL,
    artifact_id       uuid        NOT NULL REFERENCES artifacts (id),
    kind              text        NOT NULL,
    expires_sim       timestamptz,
    catalogue_version int,
    created_sim       timestamptz NOT NULL,
    created_real      timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE fault_rules (
    generation_id bigint      NOT NULL REFERENCES generations (id),
    id            text        NOT NULL,
    priority      int         NOT NULL DEFAULT 0,
    match         jsonb       NOT NULL DEFAULT '{}',
    phase         text        NOT NULL,
    effect        jsonb       NOT NULL,
    max_hits      int,
    hits          int         NOT NULL DEFAULT 0,
    enabled       boolean     NOT NULL DEFAULT true,
    created_real  timestamptz NOT NULL DEFAULT now(),
    disarmed_real timestamptz,
    PRIMARY KEY (generation_id, id)
);

CREATE TABLE fault_hits (
    id            bigserial   PRIMARY KEY,
    generation_id bigint      NOT NULL,
    rule_id       text        NOT NULL,
    trace_id      text        NOT NULL,
    phase         text        NOT NULL,
    at_real       timestamptz NOT NULL DEFAULT now(),
    at_sim        timestamptz,
    UNIQUE (generation_id, rule_id, trace_id, phase),
    FOREIGN KEY (generation_id, rule_id) REFERENCES fault_rules (generation_id, id)
);

CREATE TABLE audit_events (
    id            bigserial   PRIMARY KEY,
    generation_id bigint,
    trace_id      text,
    actor         text        NOT NULL,
    kind          text        NOT NULL,
    details       jsonb       NOT NULL DEFAULT '{}',
    at_real       timestamptz NOT NULL DEFAULT now(),
    at_sim        timestamptz
);
CREATE INDEX audit_events_listing ON audit_events (at_real, id);

CREATE TABLE requests (
    id              bigserial   PRIMARY KEY,
    trace_id        text        NOT NULL UNIQUE,
    generation_id   bigint,
    at_real         timestamptz NOT NULL DEFAULT now(),
    at_sim          timestamptz,
    service         text        NOT NULL,
    operation       text        NOT NULL,
    provider_id     text,
    http_status     int         NOT NULL,
    outcome         text        NOT NULL,
    error_class     text,
    schema_name     text,
    xml_path        text,
    phase           text,
    duration_ms     int         NOT NULL DEFAULT 0,
    rule_ids        text[]      NOT NULL DEFAULT '{}',
    fault_id        text,
    report_id       uuid,
    detail          text
);
CREATE INDEX requests_listing ON requests (at_real, id);

CREATE TABLE admin_idempotency (
    operator     text        NOT NULL,
    idem_key     text        NOT NULL,
    request_hash bytea       NOT NULL,
    status       int         NOT NULL,
    response     jsonb       NOT NULL,
    created_real timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (operator, idem_key)
);

CREATE TABLE worker_heartbeats (
    worker_id    text        PRIMARY KEY,
    pid          int         NOT NULL,
    started_real timestamptz NOT NULL,
    beat_real    timestamptz NOT NULL
);
