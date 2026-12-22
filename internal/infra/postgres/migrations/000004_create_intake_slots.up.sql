-- Слоты приёмки FBO. Склад публикует расписание, продавец выбирает слот.
CREATE TABLE IF NOT EXISTS intake_slots (
    id UUID PRIMARY KEY,

    warehouse_id UUID NOT NULL,
    zone_id UUID,                   -- nullable: слот на весь склад

    start_time TIMESTAMPTZ NOT NULL,
    end_time TIMESTAMPTZ NOT NULL,

    -- Вместимость слота в тех же единицах, что и zone.total_capacity.
    max_capacity NUMERIC(12,2) NOT NULL CHECK (max_capacity > 0),
    booked_capacity NUMERIC(12,2) NOT NULL DEFAULT 0 CHECK (booked_capacity >= 0),

    is_active BOOLEAN NOT NULL DEFAULT TRUE,

    created_at TIMESTAMP NOT NULL DEFAULT now(),

    CONSTRAINT fk_slot_warehouse
        FOREIGN KEY (warehouse_id) REFERENCES warehouses(id) ON DELETE CASCADE,
    CONSTRAINT fk_slot_zone
        FOREIGN KEY (zone_id) REFERENCES warehouse_zones(id) ON DELETE SET NULL,

    CONSTRAINT chk_slot_time_range CHECK (end_time > start_time),
    CONSTRAINT chk_slot_capacity CHECK (booked_capacity <= max_capacity)
);

CREATE INDEX IF NOT EXISTS idx_slots_warehouse_id ON intake_slots(warehouse_id);
CREATE INDEX IF NOT EXISTS idx_slots_start_time ON intake_slots(start_time);
CREATE INDEX IF NOT EXISTS idx_slots_is_active ON intake_slots(is_active);
