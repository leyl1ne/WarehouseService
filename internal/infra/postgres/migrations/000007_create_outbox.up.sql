-- Outbox-таблица для надёжной публикации событий в Kafka.
-- Запись в outbox происходит в той же БД-транзакции, что и бизнес-изменение.
-- Отдельный publisher читает непубликованные строки, отправляет в Kafka,
-- помечает published_at.
CREATE TABLE IF NOT EXISTS outbox (
    id UUID PRIMARY KEY,

    aggregate_type TEXT NOT NULL,           -- 'intake_request', 'warehouse_zone', ...
    aggregate_id UUID NOT NULL,
    event_type TEXT NOT NULL,               -- 'warehouse.intake.completed', ...
    payload JSONB NOT NULL,

    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    published_at TIMESTAMPTZ                -- null = ещё не отправлено
);

CREATE INDEX IF NOT EXISTS idx_outbox_unpublished
    ON outbox(created_at)
    WHERE published_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_outbox_aggregate
    ON outbox(aggregate_type, aggregate_id);
