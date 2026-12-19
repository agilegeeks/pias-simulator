-- M6: SIPE (electronic prescription) simulation. Everything is generation-scoped and
-- synthetic. A number is a row (state machine), a prescription is created only when the
-- number leaves `allocated`, and every transition is an auditable event. No raw payload
-- is stored: `doc` keeps the normalized, allow-listed attributes only.

CREATE TABLE rx_series (
    id              bigserial   PRIMARY KEY,
    generation_id   bigint      NOT NULL REFERENCES generations (id),
    provider_id     text        NOT NULL,
    category_code   text        NOT NULL,
    org_unit_code   text        NOT NULL,
    sub_unit_code   text        NOT NULL DEFAULT '',
    is_online       boolean     NOT NULL,
    series          text        NOT NULL CHECK (series ~ '^[A-Z]{6}$'),
    first_no        bigint      NOT NULL CHECK (first_no >= 1),
    last_no         bigint      NOT NULL,
    valid_from      date        NOT NULL,
    generated_sim   timestamptz NOT NULL,
    created_real    timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (generation_id, provider_id) REFERENCES providers (generation_id, id),
    CHECK (last_no >= first_no),
    -- the interval of numbers of one series can never overlap, whatever the application does
    EXCLUDE USING gist (generation_id WITH =, series WITH =, int8range(first_no, last_no, '[]') WITH &&)
);
CREATE INDEX rx_series_owner ON rx_series (generation_id, provider_id, category_code, sub_unit_code, is_online);

CREATE TABLE rx_numbers (
    generation_id   bigint NOT NULL REFERENCES generations (id),
    series          text   NOT NULL,
    no              bigint NOT NULL,
    series_id       bigint NOT NULL REFERENCES rx_series (id),
    provider_id     text   NOT NULL,
    state           text   NOT NULL CHECK (state IN ('allocated', 'prescribed', 'cancelled', 'dispensed_fixture')),
    version         int    NOT NULL DEFAULT 1,
    prescription_id uuid,
    PRIMARY KEY (generation_id, series, no)
);
CREATE INDEX rx_numbers_owner ON rx_numbers (generation_id, provider_id, state);

CREATE TABLE prescriptions (
    id                uuid        PRIMARY KEY,
    generation_id     bigint      NOT NULL REFERENCES generations (id),
    provider_id       text        NOT NULL,
    series            text        NOT NULL,
    no                bigint      NOT NULL,
    stencil           text        NOT NULL,
    contract_no       text        NOT NULL,
    prescription_date date        NOT NULL,
    state             text        NOT NULL CHECK (state IN ('prescribed', 'cancelled', 'dispensed_fixture')),
    ref_id            bigint      NOT NULL,
    doc               jsonb       NOT NULL,
    content_hash      bytea       NOT NULL,
    cancel_reason     text,
    version           int         NOT NULL DEFAULT 1,
    created_sim       timestamptz NOT NULL,
    updated_sim       timestamptz NOT NULL,
    FOREIGN KEY (generation_id, series, no) REFERENCES rx_numbers (generation_id, series, no),
    UNIQUE (generation_id, series, no),
    UNIQUE (generation_id, ref_id)
);
CREATE INDEX prescriptions_owner ON prescriptions (generation_id, provider_id, prescription_date);

CREATE TABLE rx_events (
    id              bigserial   PRIMARY KEY,
    generation_id   bigint      NOT NULL REFERENCES generations (id),
    series          text        NOT NULL,
    no              bigint      NOT NULL,
    prescription_id uuid,
    kind            text        NOT NULL,
    from_state      text,
    to_state        text,
    actor           text        NOT NULL,
    reason          text,
    trace_id        text,
    at_sim          timestamptz NOT NULL,
    at_real         timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX rx_events_key ON rx_events (generation_id, series, no, id);

-- An explicit relation between a prescription and a (fictional) pharmacy: nothing else
-- gives a pharmacy principal access to a prescription.
CREATE TABLE rx_shares (
    generation_id        bigint      NOT NULL REFERENCES generations (id),
    prescription_id      uuid        NOT NULL REFERENCES prescriptions (id),
    pharmacy_provider_id text        NOT NULL,
    created_sim          timestamptz NOT NULL,
    PRIMARY KEY (generation_id, prescription_id, pharmacy_provider_id),
    FOREIGN KEY (generation_id, pharmacy_provider_id) REFERENCES providers (generation_id, id)
);

CREATE SEQUENCE rx_ref_seq START 700001;
