-- Позиции FBO-заявки: товар + ожидаемое количество + сертификат + даты партии.
CREATE TABLE IF NOT EXISTS intake_request_items (
    id UUID PRIMARY KEY,

    intake_request_id UUID NOT NULL,

    -- product_id и certificate_id ссылаются на другие БД — без FK.
    product_id UUID NOT NULL,
    certificate_id UUID,                  -- nullable: можно привязать позже

    expected_quantity NUMERIC(12,2) NOT NULL CHECK (expected_quantity > 0),
    received_quantity NUMERIC(12,2),      -- null пока не подтверждено

    -- Данные партии (передаются в ProductService при создании product_batches).
    batch_number TEXT,
    production_date DATE,
    expiration_date DATE,

    -- Требуемая зона хранения товара (берётся из ProductService.storage_requirements).
    temperature_zone TEXT NOT NULL
        CHECK (temperature_zone IN ('frozen', 'chilled', 'ambient', 'hot')),

    created_at TIMESTAMP NOT NULL DEFAULT now(),
    updated_at TIMESTAMP NOT NULL DEFAULT now(),

    CONSTRAINT fk_item_intake
        FOREIGN KEY (intake_request_id)
        REFERENCES intake_requests(id)
        ON DELETE CASCADE
);

CREATE INDEX IF NOT EXISTS idx_intake_items_request_id ON intake_request_items(intake_request_id);
CREATE INDEX IF NOT EXISTS idx_intake_items_product_id ON intake_request_items(product_id);
CREATE INDEX IF NOT EXISTS idx_intake_items_certificate ON intake_request_items(certificate_id);
