-- M4: virtual card reader (local project protocol, spec section 13) and operator UI sessions.
-- Card tables are generation-scoped: a scenario reset retires readers, insertions,
-- sessions and artifacts together with everything else. No real PIN is ever stored.

CREATE TABLE card_cards (
    generation_id bigint  NOT NULL REFERENCES generations (id),
    alias         text    NOT NULL,
    kind          text    NOT NULL CHECK (kind IN ('EHC', 'CEI')),
    state         text    NOT NULL CHECK (state IN ('active', 'blocked', 'expired', 'inactive')),
    person_alias  text    NOT NULL,
    wrong_pins    int     NOT NULL DEFAULT 0,
    PRIMARY KEY (generation_id, alias)
);

CREATE TABLE card_readers (
    generation_id bigint  NOT NULL REFERENCES generations (id),
    id            text    NOT NULL,
    label         text    NOT NULL,
    connected     boolean NOT NULL DEFAULT true,
    network_up    boolean NOT NULL DEFAULT true,
    pin_mode      text    NOT NULL DEFAULT 'pin_ok' CHECK (pin_mode IN ('pin_ok', 'pin_wrong')),
    card_alias    text,
    insertion_id  text,
    authenticated boolean NOT NULL DEFAULT false,
    insertion_seq int     NOT NULL DEFAULT 0,
    updated_real  timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (generation_id, id),
    FOREIGN KEY (generation_id, card_alias) REFERENCES card_cards (generation_id, alias),
    CHECK (insertion_id IS NULL OR card_alias IS NOT NULL),
    CHECK (NOT authenticated OR card_alias IS NOT NULL)
);

CREATE TABLE card_insertions (
    generation_id  bigint      NOT NULL REFERENCES generations (id),
    insertion_id   text        NOT NULL,
    reader_id      text        NOT NULL,
    card_alias     text        NOT NULL,
    inserted_real  timestamptz NOT NULL DEFAULT now(),
    removed_real   timestamptz,
    end_reason     text,
    PRIMARY KEY (generation_id, insertion_id)
);

CREATE TABLE card_sessions (
    generation_id bigint      NOT NULL REFERENCES generations (id),
    token_digest  bytea       NOT NULL,
    reader_id     text        NOT NULL,
    insertion_id  text        NOT NULL,
    context       text        NOT NULL,
    created_sim   timestamptz NOT NULL,
    expires_sim   timestamptz NOT NULL,
    revoked_real  timestamptz,
    revoke_reason text,
    PRIMARY KEY (generation_id, token_digest)
);

-- Artifacts are opaque, test-only values (simulated=true). One artifact per service_id:
-- the unique key is what prevents duplicates after offline reconciliation or retries.
CREATE TABLE card_artifacts (
    generation_id bigint      NOT NULL REFERENCES generations (id),
    service_id    text        NOT NULL,
    artifact      text        NOT NULL,
    insertion_id  text        NOT NULL,
    card_alias    text        NOT NULL,
    digest        text        NOT NULL,
    physician     text        NOT NULL,
    patient_alias text        NOT NULL,
    created_sim   timestamptz NOT NULL,
    via           text        NOT NULL CHECK (via IN ('online', 'reconciliation')),
    PRIMARY KEY (generation_id, service_id)
);

-- Services that were confirmed while the network was down. They stay pending until an
-- explicit reconciliation; nothing turns them into a validation automatically.
CREATE TABLE card_local_services (
    generation_id bigint      NOT NULL REFERENCES generations (id),
    service_id    text        NOT NULL,
    reader_id     text        NOT NULL,
    insertion_id  text        NOT NULL,
    card_alias    text        NOT NULL,
    digest        text        NOT NULL,
    physician     text        NOT NULL,
    patient_alias text        NOT NULL,
    status        text        NOT NULL CHECK (status IN ('pending_reconciliation', 'reconciled')),
    created_sim   timestamptz NOT NULL,
    reconciled_sim timestamptz,
    PRIMARY KEY (generation_id, service_id)
);

-- Short pairing tokens issued by the operator and bound to one declared local origin.
CREATE TABLE card_pairings (
    generation_id bigint      NOT NULL REFERENCES generations (id),
    token_digest  bytea       NOT NULL,
    origin        text        NOT NULL,
    created_real  timestamptz NOT NULL DEFAULT now(),
    expires_real  timestamptz NOT NULL,
    revoked_real  timestamptz,
    PRIMARY KEY (generation_id, token_digest)
);

-- Cookie sessions of the operator UI (spec 11). The cookie value is only stored hashed;
-- the CSRF value is bound to the session and is not a credential on its own.
CREATE TABLE ui_sessions (
    id_digest    bytea       PRIMARY KEY,
    role         text        NOT NULL CHECK (role IN ('viewer', 'operator')),
    csrf         text        NOT NULL,
    created_real timestamptz NOT NULL DEFAULT now(),
    expires_real timestamptz NOT NULL
);
