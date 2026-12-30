-- SPDX-License-Identifier: Apache-2.0
-- The order in which each user has sorted the sub-channels of a channel in the
-- sidebar.

-- +goose Up
-- A row stays when the order is cleared, so that revision only ever goes up.
CREATE TABLE sidebar_orders (
    identity_id       TEXT NOT NULL REFERENCES identities(id) ON DELETE CASCADE,
    parent_channel_id INTEGER NOT NULL REFERENCES channels(id) ON DELETE CASCADE,
    revision          INTEGER NOT NULL,
    PRIMARY KEY (identity_id, parent_channel_id)
);
CREATE INDEX idx_sidebar_orders_parent ON sidebar_orders(parent_channel_id);

-- A child that is hidden, archived or moved away keeps its row, and so its place.
CREATE TABLE sidebar_order_children (
    identity_id       TEXT NOT NULL,
    parent_channel_id INTEGER NOT NULL,
    child_channel_id  INTEGER NOT NULL REFERENCES channels(id) ON DELETE CASCADE,
    position          INTEGER NOT NULL,
    PRIMARY KEY (identity_id, parent_channel_id, child_channel_id),
    FOREIGN KEY (identity_id, parent_channel_id)
        REFERENCES sidebar_orders(identity_id, parent_channel_id) ON DELETE CASCADE
);
CREATE INDEX idx_sidebar_order_children_child ON sidebar_order_children(child_channel_id);

-- +goose Down
DROP TABLE sidebar_order_children;
DROP TABLE sidebar_orders;
