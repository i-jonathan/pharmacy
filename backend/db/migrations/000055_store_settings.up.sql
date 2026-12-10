-- The pharmacy's own details (T-030): its name on every screen and slip, and the address, phone
-- and footer printed on receipts. One row, edited from Administration -> Store.
CREATE TABLE store_settings (
    id SMALLINT PRIMARY KEY DEFAULT 1 CHECK (id = 1),
    name TEXT NOT NULL CHECK (char_length(name) BETWEEN 1 AND 80),
    address TEXT NOT NULL DEFAULT '' CHECK (char_length(address) <= 200),
    phone TEXT NOT NULL DEFAULT '' CHECK (char_length(phone) <= 40),
    receipt_footer TEXT NOT NULL DEFAULT 'Thank you' CHECK (char_length(receipt_footer) <= 200),
    version INTEGER NOT NULL DEFAULT 1,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_by_id INTEGER REFERENCES users(id)
);

-- The name every screen showed before this setting existed.
INSERT INTO store_settings (name) VALUES ('Primocrest Pharmacy');
