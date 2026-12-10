CREATE TABLE payments (
    payment_id text PRIMARY KEY,
    paid_cents integer NOT NULL CHECK (paid_cents > 0),
    refunded_cents integer NOT NULL DEFAULT 0 CHECK (refunded_cents >= 0)
);

CREATE TABLE refunds (
    refund_id text PRIMARY KEY,
    payment_id text NOT NULL REFERENCES payments (payment_id),
    amount_cents integer NOT NULL CHECK (amount_cents > 0),
    status text NOT NULL
);

CREATE SEQUENCE order_numbers;

CREATE TABLE orders (
    id text PRIMARY KEY,
    total_cents integer NOT NULL CHECK (total_cents > 0)
);

INSERT INTO payments (payment_id, paid_cents) VALUES ('payment-1', 1000);
