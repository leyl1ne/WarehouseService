-- Температурные зоны склада. Один склад может иметь несколько зон
-- (например, frozen + chilled + ambient). На зону — отдельная capacity.
CREATE TABLE IF NOT EXISTS warehouse_zones (
    id UUID PRIMARY KEY,

    warehouse_id UUID NOT NULL,

    temperature_zone TEXT NOT NULL
        CHECK (temperature_zone IN ('frozen', 'chilled', 'ambient', 'hot')),

    -- Целевые параметры хранения. Используются для аудита и алертов.
    temperature_min NUMERIC(4,1) NOT NULL,
    temperature_max NUMERIC(4,1) NOT NULL,
    humidity_min NUMERIC(4,1),
    humidity_max NUMERIC(4,1),

    -- Вместимость зоны в условных единицах склада (для MVP — килограммы).
    total_capacity NUMERIC(12,2) NOT NULL CHECK (total_capacity > 0),
    used_capacity NUMERIC(12,2) NOT NULL DEFAULT 0 CHECK (used_capacity >= 0),

    -- free_capacity вычисляется автоматически, не записывается напрямую.
    free_capacity NUMERIC(12,2) GENERATED ALWAYS AS (total_capacity - used_capacity) STORED,

    is_active BOOLEAN NOT NULL DEFAULT TRUE,

    created_at TIMESTAMP NOT NULL DEFAULT now(),
    updated_at TIMESTAMP NOT NULL DEFAULT now(),

    CONSTRAINT fk_zone_warehouse
        FOREIGN KEY (warehouse_id)
        REFERENCES warehouses(id)
        ON DELETE CASCADE,

    -- На одном складе не может быть двух зон одного типа.
    CONSTRAINT uq_zone_warehouse_temp UNIQUE (warehouse_id, temperature_zone),

    CONSTRAINT chk_zone_temp_range CHECK (temperature_min <= temperature_max)
);

CREATE INDEX IF NOT EXISTS idx_zones_warehouse_id ON warehouse_zones(warehouse_id);
CREATE INDEX IF NOT EXISTS idx_zones_temperature_zone ON warehouse_zones(temperature_zone);
CREATE INDEX IF NOT EXISTS idx_zones_free_capacity ON warehouse_zones(free_capacity);
