-- M5: clinic (CLIN) and ambulatory recovery (RECA) profiles. The physician speciality
-- model is generation-scoped like the rest of the reference data. Reports, jobs, the
-- catalogues and the contracts already carry a category/type column, so no other table
-- changes: a profile is data plus code, never a copy of the MF tables.

CREATE TABLE physician_specialities (
    id              bigserial PRIMARY KEY,
    generation_id   bigint    NOT NULL,
    contract_id     text      NOT NULL,
    provider_id     text      NOT NULL,
    stencil         text      NOT NULL,
    speciality_code text      NOT NULL,
    valid_during    daterange NOT NULL,
    FOREIGN KEY (generation_id, contract_id, provider_id) REFERENCES contracts (generation_id, id, provider_id),
    FOREIGN KEY (generation_id, stencil) REFERENCES physicians (generation_id, stencil)
);
CREATE INDEX physician_specialities_gen ON physician_specialities (generation_id, contract_id, stencil);
