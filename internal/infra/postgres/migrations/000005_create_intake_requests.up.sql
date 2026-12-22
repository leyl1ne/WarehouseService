-- FBO-заявка на приёмку партии от продавца.
-- Жизненный цикл: created → scheduled → received → completed | rejected
CREATE TABLE IF NOT EXISTS intake_requests (
    id UUID PRIMARY KEY,

    -- Компания-продавец (из UserService.companies). FK не ставим.
    seller_company_id UUID NOT NULL,

    warehouse_id UUID,                -- null пока склад не выбран
    zone_id UUID,                     -- null пока слот не выбран
    slot_id UUID,                     -- null пока слот не выбран

    status TEXT NOT NULL DEFAULT 'created'
        CHECK (status IN ('created', 'scheduled', 'received', 'completed', 'rejected')),

    -- Заполняется при reject.
    rejection_reason TEXT,
    -- Текстовые детали отклонения (RejectIntakeRequest.details). В исходной
    -- warehouse_schema.sql колонки нет — добавлена, чтобы не терять details.
    rejection_details TEXT,
    rejected_by UUID,                 -- user_id оператора склада

    -- Заполняется при receive/complete.
    received_by UUID,                 -- user_id оператора склада (WAREHOUSE role)

    created_at TIMESTAMP NOT NULL DEFAULT now(),
    updated_at TIMESTAMP NOT NULL DEFAULT now(),
    scheduled_at TIMESTAMP,
    received_at TIMESTAMP,
    completed_at TIMESTAMP,

    CONSTRAINT fk_intake_warehouse
        FOREIGN KEY (warehouse_id) REFERENCES warehouses(id),
    CONSTRAINT fk_intake_zone
        FOREIGN KEY (zone_id) REFERENCES warehouse_zones(id),
    CONSTRAINT fk_intake_slot
        FOREIGN KEY (slot_id) REFERENCES intake_slots(id)
);

CREATE INDEX IF NOT EXISTS idx_intake_seller_company_id ON intake_requests(seller_company_id);
CREATE INDEX IF NOT EXISTS idx_intake_warehouse_id ON intake_requests(warehouse_id);
CREATE INDEX IF NOT EXISTS idx_intake_status ON intake_requests(status);
CREATE INDEX IF NOT EXISTS idx_intake_slot_id ON intake_requests(slot_id);
