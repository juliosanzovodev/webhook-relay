CREATE TABLE endpoints (
    id UUID PRIMARY KEY,
    url TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE endpoint_subscriptions (
    endpoint_id UUID NOT NULL REFERENCES endpoints(id) ON DELETE CASCADE,
    event_type VARCHAR(128) NOT NULL,
    PRIMARY KEY (endpoint_id, event_type)
);
