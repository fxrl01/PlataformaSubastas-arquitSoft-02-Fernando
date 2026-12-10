-- =========================================================================
-- ESQUEMA DDL RELACIONAL: LIVEBID PLATAFORMA DE SUBASTAS EN TIEMPO REAL
-- =========================================================================

CREATE EXTENSION IF NOT EXISTS "uuid-ossp";

-- 1. Tabla de Usuarios e Identidad
CREATE TABLE IF NOT EXISTS usuarios (
    id VARCHAR(64) PRIMARY KEY,
    nombre VARCHAR(120) NOT NULL,
    email VARCHAR(150) UNIQUE NOT NULL,
    password_hash TEXT NOT NULL DEFAULT '',
    rol VARCHAR(30) NOT NULL CHECK (rol IN ('POSTOR', 'MARTILLERO', 'VENDEDOR', 'ADMIN')),
    rol_solicitado VARCHAR(30) NOT NULL DEFAULT 'POSTOR',
    estado VARCHAR(30) NOT NULL DEFAULT 'PENDIENTE'
        CHECK (estado IN ('PENDIENTE', 'ACTIVO', 'SUSPENDIDO', 'BLOQUEADO')),
    email_verificado BOOLEAN NOT NULL DEFAULT FALSE,
    email_otp_hash VARCHAR(128) NOT NULL DEFAULT '',
    email_otp_expires_at TIMESTAMP WITH TIME ZONE,
    password_reset_hash VARCHAR(128) NOT NULL DEFAULT '',
    password_reset_expires_at TIMESTAMP WITH TIME ZONE,
    two_factor_enabled BOOLEAN NOT NULL DEFAULT FALSE,
    two_factor_method VARCHAR(20) NOT NULL DEFAULT '',
    two_factor_secret VARCHAR(128) NOT NULL DEFAULT '',
    kyc_aprobado BOOLEAN DEFAULT FALSE,
    documento_identidad VARCHAR(64) DEFAULT '',
    telefono VARCHAR(40) DEFAULT '',
    wallet_address VARCHAR(120) DEFAULT '',
    created_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP
);

ALTER TABLE usuarios ADD COLUMN IF NOT EXISTS password_hash TEXT NOT NULL DEFAULT '';
ALTER TABLE usuarios ADD COLUMN IF NOT EXISTS rol_solicitado VARCHAR(30) NOT NULL DEFAULT 'POSTOR';
ALTER TABLE usuarios ADD COLUMN IF NOT EXISTS estado VARCHAR(30) NOT NULL DEFAULT 'PENDIENTE';
ALTER TABLE usuarios ADD COLUMN IF NOT EXISTS email_verificado BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE usuarios ADD COLUMN IF NOT EXISTS email_otp_hash VARCHAR(128) NOT NULL DEFAULT '';
ALTER TABLE usuarios ADD COLUMN IF NOT EXISTS email_otp_expires_at TIMESTAMP WITH TIME ZONE;
ALTER TABLE usuarios ADD COLUMN IF NOT EXISTS password_reset_hash VARCHAR(128) NOT NULL DEFAULT '';
ALTER TABLE usuarios ADD COLUMN IF NOT EXISTS password_reset_expires_at TIMESTAMP WITH TIME ZONE;
ALTER TABLE usuarios ADD COLUMN IF NOT EXISTS two_factor_enabled BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE usuarios ADD COLUMN IF NOT EXISTS two_factor_method VARCHAR(20) NOT NULL DEFAULT '';
ALTER TABLE usuarios ADD COLUMN IF NOT EXISTS two_factor_secret VARCHAR(128) NOT NULL DEFAULT '';
CREATE INDEX IF NOT EXISTS idx_usuarios_pwd_reset_hash ON usuarios(password_reset_hash) WHERE password_reset_hash <> '';
ALTER TABLE usuarios ADD COLUMN IF NOT EXISTS documento_identidad VARCHAR(64) DEFAULT '';
ALTER TABLE usuarios ADD COLUMN IF NOT EXISTS telefono VARCHAR(40) DEFAULT '';
ALTER TABLE usuarios ADD COLUMN IF NOT EXISTS wallet_address VARCHAR(120) DEFAULT '';
ALTER TABLE usuarios ADD COLUMN IF NOT EXISTS updated_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP;

CREATE TABLE IF NOT EXISTS refresh_tokens (
    token_hash VARCHAR(64) PRIMARY KEY,
    user_id VARCHAR(64) NOT NULL REFERENCES usuarios(id) ON DELETE CASCADE,
    expires_at TIMESTAMP WITH TIME ZONE NOT NULL,
    revoked_at TIMESTAMP WITH TIME ZONE,
    created_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP
);

CREATE INDEX IF NOT EXISTS idx_refresh_tokens_user ON refresh_tokens(user_id);

-- 2. Tabla de Subastas y Lotes
CREATE TABLE IF NOT EXISTS subastas (
    id VARCHAR(64) PRIMARY KEY,
    vendedor_id VARCHAR(64) REFERENCES usuarios(id),
    martillero_id VARCHAR(64) REFERENCES usuarios(id),
    titulo VARCHAR(255) NOT NULL,
    descripcion TEXT,
    precio_base NUMERIC(12, 2) NOT NULL CHECK (precio_base > 0),
    incremento_minimo NUMERIC(12, 2) NOT NULL CHECK (incremento_minimo > 0),
    precio_actual NUMERIC(12, 2) NOT NULL,
    postor_lider_id VARCHAR(64) REFERENCES usuarios(id),
    estado VARCHAR(30) NOT NULL CHECK (estado IN ('PENDIENTE', 'ACTIVA', 'EN_CONTEO', 'CERRADA', 'PROGRAMADA', 'EN_CONTEO_MARTILLO', 'ADJUDICADA', 'DESIERTA', 'CANCELADA')),
    encargado_json JSONB DEFAULT '{}'::jsonb,
    detalles_lote_json JSONB DEFAULT '{}'::jsonb,
    inicio_programado TIMESTAMP WITH TIME ZONE NOT NULL DEFAULT CURRENT_TIMESTAMP,
    fin_programado TIMESTAMP WITH TIME ZONE NOT NULL,
    created_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP
);

ALTER TABLE subastas ADD COLUMN IF NOT EXISTS vendedor_id VARCHAR(64) REFERENCES usuarios(id);
ALTER TABLE subastas ADD COLUMN IF NOT EXISTS martillero_id VARCHAR(64) REFERENCES usuarios(id);
ALTER TABLE subastas ADD COLUMN IF NOT EXISTS encargado_json JSONB DEFAULT '{}'::jsonb;
ALTER TABLE subastas ADD COLUMN IF NOT EXISTS detalles_lote_json JSONB DEFAULT '{}'::jsonb;
ALTER TABLE subastas ADD COLUMN IF NOT EXISTS inicio_programado TIMESTAMP WITH TIME ZONE NOT NULL DEFAULT CURRENT_TIMESTAMP;
ALTER TABLE subastas DROP CONSTRAINT IF EXISTS subastas_estado_check;
ALTER TABLE subastas ADD CONSTRAINT subastas_estado_check
    CHECK (estado IN ('PENDIENTE', 'ACTIVA', 'EN_CONTEO', 'CERRADA', 'PROGRAMADA', 'EN_CONTEO_MARTILLO', 'ADJUDICADA', 'DESIERTA', 'CANCELADA'));

-- Índices de alto rendimiento para sala en vivo y catálogo ordenado
CREATE INDEX IF NOT EXISTS idx_subastas_estado ON subastas(estado);
CREATE INDEX IF NOT EXISTS idx_subastas_fin ON subastas(fin_programado);
CREATE INDEX IF NOT EXISTS idx_subastas_created_at ON subastas(created_at DESC);

-- 3. Tabla de Depósitos en Custodia (Escrow)
CREATE TABLE IF NOT EXISTS garantias (
    id VARCHAR(64) PRIMARY KEY,
    subasta_id VARCHAR(64) NOT NULL REFERENCES subastas(id) ON DELETE CASCADE,
    postor_id VARCHAR(64) NOT NULL REFERENCES usuarios(id),
    monto_retenido NUMERIC(12, 2) NOT NULL CHECK (monto_retenido > 0),
    autorizacion_bancaria_id VARCHAR(100) NOT NULL,
    estado VARCHAR(30) NOT NULL CHECK (estado IN ('RETENIDA', 'CAPTURADA_COBRO', 'LIBERADA')),
    score_confianza_ia INT NOT NULL CHECK (score_confianza_ia BETWEEN 0 AND 100),
    fecha_retencion TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP
);

CREATE INDEX IF NOT EXISTS idx_garantias_subasta_postor ON garantias(subasta_id, postor_id, estado);
CREATE UNIQUE INDEX IF NOT EXISTS uq_garantia_retenida_subasta_postor
    ON garantias(subasta_id, postor_id) WHERE estado = 'RETENIDA';

-- 4. Tabla de Historial Inmutable de Pujas
CREATE TABLE IF NOT EXISTS pujas (
    id VARCHAR(64) PRIMARY KEY,
    subasta_id VARCHAR(64) NOT NULL REFERENCES subastas(id) ON DELETE CASCADE,
    postor_id VARCHAR(64) NOT NULL REFERENCES usuarios(id),
    monto NUMERIC(12, 2) NOT NULL CHECK (monto > 0),
    correlativo INT NOT NULL,
    timestamp_oficial TIMESTAMP WITH TIME ZONE NOT NULL,
    anti_sniping_disparado BOOLEAN DEFAULT FALSE,
    idempotency_key VARCHAR(128),
    hash_auditoria VARCHAR(64),
    created_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP,
    CONSTRAINT uq_subasta_correlativo UNIQUE (subasta_id, correlativo)
);

ALTER TABLE pujas ADD COLUMN IF NOT EXISTS idempotency_key VARCHAR(128);
CREATE UNIQUE INDEX IF NOT EXISTS uq_pujas_idempotency
    ON pujas(subasta_id, postor_id, idempotency_key)
    WHERE idempotency_key IS NOT NULL;

CREATE INDEX IF NOT EXISTS idx_pujas_subasta_correlativo ON pujas(subasta_id, correlativo DESC);

-- 5. Tabla de Auditoría Legal y Trazabilidad Forense
CREATE TABLE IF NOT EXISTS logs_auditoria (
    id BIGSERIAL PRIMARY KEY,
    subasta_id VARCHAR(64) NOT NULL,
    evento VARCHAR(60) NOT NULL,
    payload JSONB NOT NULL,
    hash_anterior VARCHAR(64),
    hash_actual VARCHAR(64) NOT NULL,
    created_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP
);

CREATE INDEX IF NOT EXISTS idx_logs_subasta_fecha ON logs_auditoria(subasta_id, created_at DESC);

-- Datos iniciales de prueba (Seed Data)
INSERT INTO usuarios (id, nombre, email, rol, kyc_aprobado)
VALUES 
    ('USR-VIP-01', 'Fernando Olivares', 'fernando@livebid.pe', 'POSTOR', TRUE),
    ('USR-RIESGO_ALTO', 'Postor Anónimo', 'riesgo@livebid.pe', 'POSTOR', FALSE),
    ('MART-01', 'Martillero Oficial', 'martillero@livebid.pe', 'MARTILLERO', TRUE)
ON CONFLICT (id) DO NOTHING;

INSERT INTO subastas (id, titulo, precio_base, incremento_minimo, precio_actual, estado, fin_programado)
VALUES 
    ('SUB-2026-001', 'Vehículo Toyota Hilux 2022 4x4', 45000.00, 1000.00, 45000.00, 'ACTIVA', CURRENT_TIMESTAMP + INTERVAL '2 hours')
ON CONFLICT (id) DO NOTHING;
