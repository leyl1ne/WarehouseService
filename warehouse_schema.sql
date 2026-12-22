-- ============================================================================
-- WarehouseService — DDL PostgreSQL
-- Сервис управления складами, температурными зонами и FBO-приёмкой партий.
-- ============================================================================

-- Справочник температурных зон. Значения фиксированы CHECK-ограничениями во
-- всех таблицах, чтобы не было расхождения с ProductService.storage_requirements.
-- frozen   : ниже -18°C   (заморозка)
-- chilled  : 0..+7°C       (охлаждёнка — молоко, мясо, сыр)
-- ambient  : +15..+25°C    (сухой склад — крупы, консервы)
-- hot      : выше +25°C    (специфично, редко используется)

CREATE TABLE IF NOT EXISTS warehouses (
    id              UUID PRIMARY KEY,

    -- company_id ссылается на companies(id) в БД UserService, но FK не ставится
    -- (database-per-service). Согласованность — через события и gRPC GetCompanyByID.
    company_id      UUID NOT NULL,

    name            TEXT NOT NULL,
    address         TEXT NOT NULL,
    city            TEXT NOT NULL,

    -- Координаты для расчёта distance_km в FindWarehousesForProduct
    latitude        NUMERIC(9,6),
    longitude       NUMERIC(9,6),

    is_active       BOOLEAN NOT NULL DEFAULT TRUE,

    created_at      TIMESTAMP NOT NULL DEFAULT now(),
    updated_at      TIMESTAMP NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_warehouses_company_id   ON warehouses(company_id);
CREATE INDEX IF NOT EXISTS idx_warehouses_city         ON warehouses(city);
CREATE INDEX IF NOT EXISTS idx_warehouses_is_active    ON warehouses(is_active);


-- Температурные зоны склада. Один склад может иметь несколько зон
-- (например, frozen + chilled + ambient). На зону — отдельная capacity.
CREATE TABLE IF NOT EXISTS warehouse_zones (
    id                  UUID PRIMARY KEY,

    warehouse_id        UUID NOT NULL,

    temperature_zone    TEXT NOT NULL
        CHECK (temperature_zone IN ('frozen', 'chilled', 'ambient', 'hot')),

    -- Целевые параметры хранения. Используются для аудита и алертов.
    temperature_min     NUMERIC(4,1) NOT NULL,
    temperature_max     NUMERIC(4,1) NOT NULL,
    humidity_min        NUMERIC(4,1),
    humidity_max        NUMERIC(4,1),

    -- Вместимость зоны в условных единицах склада (для MVP — килограммы).
    total_capacity      NUMERIC(12,2) NOT NULL CHECK (total_capacity > 0),
    used_capacity       NUMERIC(12,2) NOT NULL DEFAULT 0 CHECK (used_capacity >= 0),

    -- free_capacity вычисляется автоматически, не записывается напрямую.
    free_capacity       NUMERIC(12,2) GENERATED ALWAYS AS (total_capacity - used_capacity) STORED,

    is_active           BOOLEAN NOT NULL DEFAULT TRUE,

    created_at          TIMESTAMP NOT NULL DEFAULT now(),
    updated_at          TIMESTAMP NOT NULL DEFAULT now(),

    CONSTRAINT fk_zone_warehouse
        FOREIGN KEY (warehouse_id)
        REFERENCES warehouses(id)
        ON DELETE CASCADE,

    -- На одном складе не может быть двух зон одного типа.
    CONSTRAINT uq_zone_warehouse_temp UNIQUE (warehouse_id, temperature_zone),

    CONSTRAINT chk_zone_temp_range CHECK (temperature_min <= temperature_max)
);

CREATE INDEX IF NOT EXISTS idx_zones_warehouse_id     ON warehouse_zones(warehouse_id);
CREATE INDEX IF NOT EXISTS idx_zones_temperature_zone ON warehouse_zones(temperature_zone);
CREATE INDEX IF NOT EXISTS idx_zones_free_capacity    ON warehouse_zones(free_capacity);


-- Какие категории товаров принимает каждый склад и в какой зоне.
-- M:M между warehouses и categories (categories живут в ProductService).
-- Используется в FindWarehousesForProduct:
--   WHERE category_id IN (...) AND temperature_zone = required AND free_capacity >= qty
CREATE TABLE IF NOT EXISTS warehouse_category_acceptance (
    id              UUID PRIMARY KEY,

    warehouse_id    UUID NOT NULL,
    zone_id         UUID NOT NULL,

    -- category_id ссылается на categories(id) в ProductService. FK не ставим.
    category_id     UUID NOT NULL,

    temperature_zone TEXT NOT NULL
        CHECK (temperature_zone IN ('frozen', 'chilled', 'ambient', 'hot')),

    created_at      TIMESTAMP NOT NULL DEFAULT now(),

    CONSTRAINT fk_acceptance_warehouse
        FOREIGN KEY (warehouse_id) REFERENCES warehouses(id) ON DELETE CASCADE,
    CONSTRAINT fk_acceptance_zone
        FOREIGN KEY (zone_id) REFERENCES warehouse_zones(id) ON DELETE CASCADE,

    -- Одна категория принимается в одной зоне склада только одной записью.
    CONSTRAINT uq_acceptance_warehouse_zone_category
        UNIQUE (warehouse_id, zone_id, category_id),

    -- zone.temperature_zone должен совпадать с заявленным в acceptance.
    -- (для гарантии_consistency_на уровне приложения; CHECK с подзапросом
    -- невозможен в PostgreSQL, поэтому проверяется в сервисе при INSERT)
    CONSTRAINT chk_acceptance_temp_zone
        CHECK (temperature_zone IN ('frozen', 'chilled', 'ambient', 'hot'))
);

CREATE INDEX IF NOT EXISTS idx_acceptance_warehouse_id    ON warehouse_category_acceptance(warehouse_id);
CREATE INDEX IF NOT EXISTS idx_acceptance_category_id     ON warehouse_category_acceptance(category_id);
CREATE INDEX IF NOT EXISTS idx_acceptance_zone_id         ON warehouse_category_acceptance(zone_id);


-- Слоты приёмки FBO. Склад публикует расписание, продавец выбирает слот.
CREATE TABLE IF NOT EXISTS intake_slots (
    id              UUID PRIMARY KEY,

    warehouse_id    UUID NOT NULL,
    zone_id         UUID,                   -- nullable: слот на весь склад

    start_time      TIMESTAMPTZ NOT NULL,
    end_time        TIMESTAMPTZ NOT NULL,

    -- Вместимость слота в тех же единицах, что и zone.total_capacity.
    max_capacity    NUMERIC(12,2) NOT NULL CHECK (max_capacity > 0),
    booked_capacity NUMERIC(12,2) NOT NULL DEFAULT 0 CHECK (booked_capacity >= 0),

    is_active       BOOLEAN NOT NULL DEFAULT TRUE,

    created_at      TIMESTAMP NOT NULL DEFAULT now(),

    CONSTRAINT fk_slot_warehouse
        FOREIGN KEY (warehouse_id) REFERENCES warehouses(id) ON DELETE CASCADE,
    CONSTRAINT fk_slot_zone
        FOREIGN KEY (zone_id) REFERENCES warehouse_zones(id) ON DELETE SET NULL,

    CONSTRAINT chk_slot_time_range CHECK (end_time > start_time),
    CONSTRAINT chk_slot_capacity   CHECK (booked_capacity <= max_capacity)
);

CREATE INDEX IF NOT EXISTS idx_slots_warehouse_id  ON intake_slots(warehouse_id);
CREATE INDEX IF NOT EXISTS idx_slots_start_time    ON intake_slots(start_time);
CREATE INDEX IF NOT EXISTS idx_slots_is_active     ON intake_slots(is_active);


-- FBO-заявка на приёмку партии от продавца.
-- Жизненный цикл: created → scheduled → received → completed | rejected
CREATE TABLE IF NOT EXISTS intake_requests (
    id                  UUID PRIMARY KEY,

    -- Компания-продавец (из UserService.companies). FK не ставим.
    seller_company_id   UUID NOT NULL,

    warehouse_id        UUID,                -- null пока склад не выбран
    zone_id             UUID,                -- null пока слот не выбран
    slot_id             UUID,                -- null пока слот не выбран

    status              TEXT NOT NULL DEFAULT 'created'
        CHECK (status IN ('created', 'scheduled', 'received', 'completed', 'rejected')),

    -- Заполняется при reject.
    rejection_reason    TEXT,
    rejected_by         UUID,                -- user_id оператора склада

    -- Заполняется при receive/complete.
    received_by         UUID,                -- user_id оператора склада (WAREHOUSE role)

    created_at          TIMESTAMP NOT NULL DEFAULT now(),
    updated_at          TIMESTAMP NOT NULL DEFAULT now(),
    scheduled_at        TIMESTAMP,
    received_at         TIMESTAMP,
    completed_at        TIMESTAMP,

    CONSTRAINT fk_intake_warehouse
        FOREIGN KEY (warehouse_id) REFERENCES warehouses(id),
    CONSTRAINT fk_intake_zone
        FOREIGN KEY (zone_id) REFERENCES warehouse_zones(id),
    CONSTRAINT fk_intake_slot
        FOREIGN KEY (slot_id) REFERENCES intake_slots(id)
);

CREATE INDEX IF NOT EXISTS idx_intake_seller_company_id ON intake_requests(seller_company_id);
CREATE INDEX IF NOT EXISTS idx_intake_warehouse_id      ON intake_requests(warehouse_id);
CREATE INDEX IF NOT EXISTS idx_intake_status            ON intake_requests(status);
CREATE INDEX IF NOT EXISTS idx_intake_slot_id           ON intake_requests(slot_id);


-- Позиции FBO-заявки: товар + ожидаемое количество + сертификат + даты партии.
CREATE TABLE IF NOT EXISTS intake_request_items (
    id                  UUID PRIMARY KEY,

    intake_request_id   UUID NOT NULL,

    -- product_id и certificate_id ссылаются на другие БД — без FK.
    product_id          UUID NOT NULL,
    certificate_id      UUID,                  -- nullable: можно привязать позже

    expected_quantity   NUMERIC(12,2) NOT NULL CHECK (expected_quantity > 0),
    received_quantity   NUMERIC(12,2),         -- null пока не подтверждено

    -- Данные партии (передаются в ProductService при создании product_batches).
    batch_number        TEXT,
    production_date     DATE,
    expiration_date     DATE,

    -- Требуемая зона хранения товара (берётся из ProductService.storage_requirements).
    temperature_zone    TEXT NOT NULL
        CHECK (temperature_zone IN ('frozen', 'chilled', 'ambient', 'hot')),

    created_at          TIMESTAMP NOT NULL DEFAULT now(),
    updated_at          TIMESTAMP NOT NULL DEFAULT now(),

    CONSTRAINT fk_item_intake
        FOREIGN KEY (intake_request_id)
        REFERENCES intake_requests(id)
        ON DELETE CASCADE
);

CREATE INDEX IF NOT EXISTS idx_intake_items_request_id    ON intake_request_items(intake_request_id);
CREATE INDEX IF NOT EXISTS idx_intake_items_product_id    ON intake_request_items(product_id);
CREATE INDEX IF NOT EXISTS idx_intake_items_certificate   ON intake_request_items(certificate_id);


-- Outbox-таблица для надёжной публикации событий в Kafka.
-- Запись в outbox происходит в той же БД-транзакции, что и бизнес-изменение.
-- Отдельный publisher читает непубликованные строки, отправляет в Kafka,
-- помечает published_at.
CREATE TABLE IF NOT EXISTS outbox (
    id              UUID PRIMARY KEY,

    aggregate_type  TEXT NOT NULL,           -- 'intake_request', 'warehouse_zone', ...
    aggregate_id    UUID NOT NULL,
    event_type      TEXT NOT NULL,           -- 'warehouse.intake.completed', ...
    payload         JSONB NOT NULL,

    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    published_at    TIMESTAMPTZ              -- null = ещё не отправлено
);

CREATE INDEX IF NOT EXISTS idx_outbox_unpublished
    ON outbox(created_at)
    WHERE published_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_outbox_aggregate
    ON outbox(aggregate_type, aggregate_id);
