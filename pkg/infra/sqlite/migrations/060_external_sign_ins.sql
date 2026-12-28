-- SPDX-License-Identifier: Apache-2.0

-- +goose Up
-- Which verified "iss" and "sub" of additional OIDC issuers signed in as which
-- identity. identities.auth_id has only a configured prefix, which another
-- issuer may have used before. Every sign-in adds its own.
CREATE TABLE external_sign_ins (
    identity_id TEXT NOT NULL REFERENCES identities(id) ON DELETE CASCADE,
    auth_id     TEXT NOT NULL,
    issuer      TEXT NOT NULL,
    subject     TEXT NOT NULL,
    PRIMARY KEY (identity_id, auth_id, issuer, subject)
);
CREATE INDEX idx_external_sign_ins_auth_id ON external_sign_ins(auth_id);
CREATE INDEX idx_external_sign_ins_subject ON external_sign_ins(issuer, subject);

-- Sessions have the verified pair too. Only a prefixed auth ID that still ends
-- in the subject is an additional issuer's; nothing is guessed for the others.
INSERT INTO external_sign_ins (identity_id, auth_id, issuer, subject)
SELECT DISTINCT i.id, i.auth_id, s.oidc_issuer, s.oidc_subject
FROM sessions s
JOIN identities i ON i.id = s.identity_id
WHERE s.auth_method = 'oidc' AND s.oidc_issuer <> '' AND s.oidc_subject <> ''
  AND length(i.auth_id) > length(s.oidc_subject)
  AND substr(i.auth_id, length(i.auth_id) - length(s.oidc_subject) + 1) = s.oidc_subject;

-- +goose Down
DROP TABLE external_sign_ins;
