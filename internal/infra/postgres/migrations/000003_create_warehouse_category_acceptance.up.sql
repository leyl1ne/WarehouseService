-- Какие категории товаров принимает каждый склад и в какой зоне.
-- M:M между warehouses и categories (categories живут в ProductService).
-- Используется в FindWarehousesForProduct.
CREATE TABLE IF NOT EXISTS warehouse_category_acceptance (
    id UUID PRIMARY KEY,

    warehouse_id UUID NOT NULL,
    zone_id UUID NOT NULL,

    -- category_id ссылается на categories(id) в ProductService. FK не ставим.
    category_id UUID NOT NULL,

    temperature_zone TEXT NOT NULL
        CHECK (temperature_zone IN ('frozen', 'chilled', 'ambient', 'hot')),

    created_at TIMESTAMP NOT NULL DEFAULT now(),

    CONSTRAINT fk_acceptance_warehouse
        FOREIGN KEY (warehouse_id) REFERENCES warehouses(id) ON DELETE CASCADE,
    CONSTRAINT fk_acceptance_zone
        FOREIGN KEY (zone_id) REFERENCES warehouse_zones(id) ON DELETE CASCADE,

    -- Одна категория принимается в одной зоне склада только одной записью.
    CONSTRAINT uq_acceptance_warehouse_zone_category
        UNIQUE (warehouse_id, zone_id, category_id),

    -- zone.temperature_zone должен совпадать с заявленным в acceptance.
    -- (CHECK с подзапросом невозможен в PostgreSQL, поэтому проверяется в сервисе при INSERT)
    CONSTRAINT chk_acceptance_temp_zone
        CHECK (temperature_zone IN ('frozen', 'chilled', 'ambient', 'hot'))
);

CREATE INDEX IF NOT EXISTS idx_acceptance_warehouse_id ON warehouse_category_acceptance(warehouse_id);
CREATE INDEX IF NOT EXISTS idx_acceptance_category_id ON warehouse_category_acceptance(category_id);
CREATE INDEX IF NOT EXISTS idx_acceptance_zone_id ON warehouse_category_acceptance(zone_id);
