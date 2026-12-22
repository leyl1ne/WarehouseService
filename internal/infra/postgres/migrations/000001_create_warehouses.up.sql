CREATE TABLE IF NOT EXISTS warehouses (
    id UUID PRIMARY KEY,

    -- company_id ссылается на companies(id) в БД UserService, но FK не ставится
    -- (database-per-service). Согласованность — через события и gRPC GetCompanyByID.
    company_id UUID NOT NULL,

    name TEXT NOT NULL,
    address TEXT NOT NULL,
    city TEXT NOT NULL,

    -- Координаты для расчёта distance_km в FindWarehousesForProduct
    latitude NUMERIC(9,6),
    longitude NUMERIC(9,6),

    is_active BOOLEAN NOT NULL DEFAULT TRUE,

    created_at TIMESTAMP NOT NULL DEFAULT now(),
    updated_at TIMESTAMP NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_warehouses_company_id ON warehouses(company_id);
CREATE INDEX IF NOT EXISTS idx_warehouses_city ON warehouses(city);
CREATE INDEX IF NOT EXISTS idx_warehouses_is_active ON warehouses(is_active);
