package postgres

const initSchemaSQL = `
CREATE TABLE IF NOT EXISTS categories (
    id         TEXT PRIMARY KEY,
    slug       TEXT NOT NULL UNIQUE,
    label      TEXT NOT NULL,
    icon       TEXT NOT NULL DEFAULT '',
    sort_order INT  NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS merchants (
    id               TEXT PRIMARY KEY,
    business_name    TEXT NOT NULL,
    owner_name       TEXT NOT NULL,
    phone            TEXT NOT NULL UNIQUE,
    city             TEXT NOT NULL DEFAULT '',
    credit_limit     NUMERIC(12,2) NOT NULL DEFAULT 0 CHECK (credit_limit >= 0),
    outstanding_debt NUMERIC(12,2) NOT NULL DEFAULT 0 CHECK (outstanding_debt >= 0),
    status           TEXT NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'suspended')),
    notes            TEXT NOT NULL DEFAULT '',
    created_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_merchants_status_updated ON merchants (status, updated_at DESC);

CREATE TABLE IF NOT EXISTS users (
    id              TEXT PRIMARY KEY,
    name            TEXT NOT NULL,
    phone           TEXT NOT NULL UNIQUE,
    email           TEXT NOT NULL DEFAULT '',
    role            TEXT NOT NULL DEFAULT 'user' CHECK (role IN ('user', 'admin')),
    account_type    TEXT NOT NULL DEFAULT 'user' CHECK (account_type IN ('user', 'merchant')),
    merchant_id     TEXT REFERENCES merchants(id) ON DELETE SET NULL,
    address         TEXT NOT NULL DEFAULT '',
    city            TEXT NOT NULL DEFAULT '',
    state           TEXT NOT NULL DEFAULT '',
    country         TEXT NOT NULL DEFAULT 'India',
    pincode         TEXT NOT NULL DEFAULT '',
    language        TEXT NOT NULL DEFAULT 'en',
    whatsapp_alerts BOOLEAN NOT NULL DEFAULT TRUE,
    password_hash   TEXT NOT NULL DEFAULT '',
    email_verified  BOOLEAN NOT NULL DEFAULT FALSE,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
ALTER TABLE users ADD COLUMN IF NOT EXISTS password_hash TEXT NOT NULL DEFAULT '';
ALTER TABLE users ADD COLUMN IF NOT EXISTS email_verified BOOLEAN NOT NULL DEFAULT FALSE;
CREATE INDEX IF NOT EXISTS idx_users_created_at ON users (created_at DESC);
CREATE UNIQUE INDEX IF NOT EXISTS uq_users_email_lower ON users (LOWER(email)) WHERE email <> '';

CREATE TABLE IF NOT EXISTS otp_codes (
    phone      TEXT PRIMARY KEY,
    code       TEXT NOT NULL,
    expires_at TIMESTAMPTZ NOT NULL,
    attempts   INT NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_otp_codes_expires_at ON otp_codes (expires_at);

CREATE TABLE IF NOT EXISTS products (
    id               TEXT PRIMARY KEY,
    sku              TEXT NOT NULL UNIQUE,
    name_en          TEXT NOT NULL,
    name_ta          TEXT NOT NULL DEFAULT '',
    brand            TEXT NOT NULL DEFAULT '',
    category         TEXT NOT NULL,
    category_id      TEXT REFERENCES categories(id) ON DELETE SET NULL,
    pack_unit        TEXT NOT NULL,
    unit_size        TEXT NOT NULL DEFAULT '',
    mrp              NUMERIC(10,2) NOT NULL CHECK (mrp >= 0),
    selling_price    NUMERIC(10,2) NOT NULL CHECK (selling_price >= 0),
    wholesale_rate   NUMERIC(10,2) NOT NULL CHECK (wholesale_rate >= 0),
    discount_type    TEXT NOT NULL DEFAULT 'none' CHECK (discount_type IN ('none', 'percent', 'flat')),
    discount_value   NUMERIC(10,2) NOT NULL DEFAULT 0,
    discount_percent INT  NOT NULL DEFAULT 0,
    label_text       TEXT NOT NULL DEFAULT '',
    label_color      TEXT NOT NULL DEFAULT '',
    image_url        TEXT NOT NULL DEFAULT '',
    stock_qty        INT  NOT NULL DEFAULT 0 CHECK (stock_qty >= 0),
    in_stock         BOOLEAN NOT NULL DEFAULT FALSE,
    featured         BOOLEAN NOT NULL DEFAULT FALSE,
    description      TEXT NOT NULL DEFAULT '',
    gst_slab         INT  NOT NULL DEFAULT 0,
    hsn              TEXT NOT NULL DEFAULT '',
    variants         JSONB NOT NULL DEFAULT '[]'::jsonb,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
ALTER TABLE products ADD COLUMN IF NOT EXISTS variants JSONB NOT NULL DEFAULT '[]'::jsonb;
CREATE INDEX IF NOT EXISTS idx_products_category_id ON products (category_id);
CREATE INDEX IF NOT EXISTS idx_products_featured_stock ON products (featured, in_stock, updated_at DESC);

CREATE TABLE IF NOT EXISTS special_offers (
    id           TEXT PRIMARY KEY,
    product_id   TEXT NOT NULL REFERENCES products(id) ON DELETE CASCADE,
    product_name TEXT NOT NULL DEFAULT '',
    scope        TEXT NOT NULL CHECK (scope IN ('global_user', 'global_merchant', 'specific_merchant', 'specific_user')),
    target_id    TEXT NOT NULL DEFAULT '',
    target_label TEXT NOT NULL DEFAULT '',
    pricing_mode TEXT NOT NULL CHECK (pricing_mode IN ('fixed_price', 'percent', 'flat')),
    value        NUMERIC(10,2) NOT NULL CHECK (value >= 0),
    min_qty      INT NOT NULL DEFAULT 1,
    label_text   TEXT NOT NULL DEFAULT '',
    label_color  TEXT NOT NULL DEFAULT '',
    active       BOOLEAN NOT NULL DEFAULT TRUE,
    starts_at    TIMESTAMPTZ,
    ends_at      TIMESTAMPTZ,
    created_by   TEXT NOT NULL DEFAULT '',
    created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (product_id, scope, target_id)
);
CREATE INDEX IF NOT EXISTS idx_special_offers_active ON special_offers (active, updated_at DESC);

CREATE TABLE IF NOT EXISTS orders (
    id               TEXT PRIMARY KEY,
    order_no         TEXT NOT NULL UNIQUE,
    user_id          TEXT REFERENCES users(id) ON DELETE SET NULL,
    merchant_id      TEXT REFERENCES merchants(id) ON DELETE SET NULL,
    buyer_name       TEXT NOT NULL,
    buyer_phone      TEXT NOT NULL,
    buyer_type       TEXT NOT NULL CHECK (buyer_type IN ('user', 'merchant')),
    item_count       INT NOT NULL DEFAULT 0,
    subtotal         NUMERIC(12,2) NOT NULL DEFAULT 0,
    discount_total   NUMERIC(12,2) NOT NULL DEFAULT 0,
    total            NUMERIC(12,2) NOT NULL DEFAULT 0,
    payment_mode     TEXT NOT NULL,
    status           TEXT NOT NULL DEFAULT 'placed',
    delivery_address JSONB NOT NULL DEFAULT '{}'::jsonb,
    dispatch_slot    TEXT NOT NULL DEFAULT '',
    month_key        TEXT NOT NULL,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_orders_user_id ON orders (user_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_orders_month_buyer ON orders (month_key, buyer_type, created_at DESC);

CREATE TABLE IF NOT EXISTS order_items (
    id         BIGSERIAL PRIMARY KEY,
    order_id   TEXT NOT NULL REFERENCES orders(id) ON DELETE CASCADE,
    product_id TEXT REFERENCES products(id) ON DELETE SET NULL,
    variant_id TEXT NOT NULL DEFAULT '',
    sku        TEXT NOT NULL,
    name_en    TEXT NOT NULL,
    image_url  TEXT NOT NULL DEFAULT '',
    pack_unit  TEXT NOT NULL,
    qty        INT  NOT NULL CHECK (qty > 0),
    mrp        NUMERIC(10,2) NOT NULL,
    unit_price NUMERIC(10,2) NOT NULL,
    line_total NUMERIC(12,2) NOT NULL
);
ALTER TABLE order_items ADD COLUMN IF NOT EXISTS variant_id TEXT NOT NULL DEFAULT '';
CREATE INDEX IF NOT EXISTS idx_order_items_order_id ON order_items (order_id);

CREATE TABLE IF NOT EXISTS merchant_ledgers (
    id            TEXT PRIMARY KEY,
    merchant_id   TEXT NOT NULL REFERENCES merchants(id) ON DELETE CASCADE,
    order_id      TEXT REFERENCES orders(id) ON DELETE SET NULL,
    type          TEXT NOT NULL CHECK (type IN ('opening', 'debt', 'payment')),
    amount        NUMERIC(12,2) NOT NULL CHECK (amount > 0),
    balance_after NUMERIC(12,2) NOT NULL CHECK (balance_after >= 0),
    note          TEXT NOT NULL DEFAULT '',
    created_by    TEXT NOT NULL DEFAULT '',
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_merchant_ledgers_merchant_id ON merchant_ledgers (merchant_id, created_at DESC);
`

const userAddressesSQL = `
CREATE TABLE IF NOT EXISTS user_addresses (
    id             TEXT PRIMARY KEY,
    user_id        TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    label          TEXT NOT NULL DEFAULT 'Home',
    recipient_name TEXT NOT NULL,
    phone          TEXT NOT NULL,
    address_line   TEXT NOT NULL,
    city           TEXT NOT NULL,
    state          TEXT NOT NULL DEFAULT '',
    country        TEXT NOT NULL DEFAULT 'India',
    pincode        TEXT NOT NULL,
    is_default     BOOLEAN NOT NULL DEFAULT FALSE,
    created_at     TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at     TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_user_addresses_user_id
    ON user_addresses (user_id, is_default DESC, updated_at DESC);

CREATE UNIQUE INDEX IF NOT EXISTS uq_user_addresses_default
    ON user_addresses (user_id)
    WHERE is_default = TRUE;

INSERT INTO user_addresses (
    id, user_id, label, recipient_name, phone, address_line, city, state, country, pincode, is_default
)
SELECT
    'addr-seed-' || u.id,
    u.id,
    CASE WHEN u.account_type = 'merchant' THEN 'Shop' ELSE 'Home' END,
    u.name,
    u.phone,
    u.address,
    u.city,
    u.state,
    CASE WHEN u.country = '' THEN 'India' ELSE u.country END,
    u.pincode,
    TRUE
FROM users u
WHERE (u.address <> '' OR u.city <> '')
  AND NOT EXISTS (SELECT 1 FROM user_addresses ua WHERE ua.user_id = u.id);
`

const refreshTokensSQL = `
CREATE TABLE IF NOT EXISTS refresh_tokens (
    id          TEXT PRIMARY KEY,
    user_id     TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    family_id   TEXT NOT NULL,
    token_hash  TEXT NOT NULL UNIQUE,
    expires_at  TIMESTAMPTZ NOT NULL,
    revoked_at  TIMESTAMPTZ,
    replaced_by TEXT NOT NULL DEFAULT '',
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_refresh_tokens_user_id ON refresh_tokens (user_id);
CREATE INDEX IF NOT EXISTS idx_refresh_tokens_family_id ON refresh_tokens (family_id);
CREATE INDEX IF NOT EXISTS idx_refresh_tokens_expires_at ON refresh_tokens (expires_at);
`

const cartItemsSQL = `
CREATE TABLE IF NOT EXISTS cart_items (
    user_id    TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    product_id TEXT NOT NULL REFERENCES products(id) ON DELETE CASCADE,
    variant_id TEXT NOT NULL DEFAULT '',
    qty        INTEGER NOT NULL CHECK (qty > 0),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (user_id, product_id, variant_id)
);

CREATE INDEX IF NOT EXISTS idx_cart_items_user_id ON cart_items (user_id);
`
