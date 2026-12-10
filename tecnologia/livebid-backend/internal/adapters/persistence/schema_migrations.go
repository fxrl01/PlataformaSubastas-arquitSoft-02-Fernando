package persistence

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"
)

// EnsureSchema aplica de forma idempotente las extensiones de esquema para RBAC,
// perfil de usuario editable, encargado oficial, ficha pericial (JSONB) y muro Social Feed.
func EnsureSchema(ctx context.Context, pool *pgxpool.Pool) error {
	const ddl = `
		ALTER TABLE usuarios ADD COLUMN IF NOT EXISTS kyc_aprobado BOOLEAN NOT NULL DEFAULT FALSE;
		ALTER TABLE usuarios ADD COLUMN IF NOT EXISTS email_verificado BOOLEAN NOT NULL DEFAULT FALSE;
		ALTER TABLE usuarios ADD COLUMN IF NOT EXISTS email_otp_hash VARCHAR(128) NOT NULL DEFAULT '';
		ALTER TABLE usuarios ADD COLUMN IF NOT EXISTS email_otp_expires_at TIMESTAMPTZ;
		ALTER TABLE usuarios ADD COLUMN IF NOT EXISTS password_reset_hash VARCHAR(128) NOT NULL DEFAULT '';
		ALTER TABLE usuarios ADD COLUMN IF NOT EXISTS password_reset_expires_at TIMESTAMPTZ;
		ALTER TABLE usuarios ADD COLUMN IF NOT EXISTS two_factor_enabled BOOLEAN NOT NULL DEFAULT FALSE;
		ALTER TABLE usuarios ADD COLUMN IF NOT EXISTS two_factor_method VARCHAR(20) NOT NULL DEFAULT '';
		ALTER TABLE usuarios ADD COLUMN IF NOT EXISTS two_factor_secret VARCHAR(128) NOT NULL DEFAULT '';
		CREATE INDEX IF NOT EXISTS idx_usuarios_pwd_reset_hash ON usuarios(password_reset_hash) WHERE password_reset_hash <> '';
		ALTER TABLE usuarios ADD COLUMN IF NOT EXISTS rol_solicitado VARCHAR(30) NOT NULL DEFAULT 'POSTOR';
		ALTER TABLE usuarios ADD COLUMN IF NOT EXISTS documento_identidad VARCHAR(64) NOT NULL DEFAULT '';
		ALTER TABLE usuarios ADD COLUMN IF NOT EXISTS telefono VARCHAR(40) NOT NULL DEFAULT '';
		ALTER TABLE usuarios ADD COLUMN IF NOT EXISTS wallet_address VARCHAR(80) NOT NULL DEFAULT '';
		ALTER TABLE usuarios ADD COLUMN IF NOT EXISTS bio TEXT NOT NULL DEFAULT '';

		UPDATE usuarios
		SET email_verificado = TRUE
		WHERE estado = 'ACTIVO' AND email_verificado = FALSE AND email_otp_hash = '';

		CREATE TABLE IF NOT EXISTS configuracion_auth_politica (
			id SMALLINT PRIMARY KEY CHECK (id = 1),
			require_email_verification BOOLEAN NOT NULL DEFAULT TRUE,
			auto_activate_verified_bidders BOOLEAN NOT NULL DEFAULT TRUE,
			auto_activate_verified_sellers BOOLEAN NOT NULL DEFAULT TRUE,
			updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP
		);
		INSERT INTO configuracion_auth_politica
			(id, require_email_verification, auto_activate_verified_bidders, auto_activate_verified_sellers)
		VALUES (1, TRUE, TRUE, TRUE)
		ON CONFLICT (id) DO NOTHING;

		ALTER TABLE subastas ADD COLUMN IF NOT EXISTS martillero_id VARCHAR(64) REFERENCES usuarios(id);
		ALTER TABLE subastas ADD COLUMN IF NOT EXISTS encargado_json JSONB NOT NULL DEFAULT '{}'::jsonb;
		ALTER TABLE subastas ADD COLUMN IF NOT EXISTS detalles_lote_json JSONB NOT NULL DEFAULT '{}'::jsonb;
		CREATE INDEX IF NOT EXISTS idx_subastas_created_at ON subastas(created_at DESC);

		CREATE TABLE IF NOT EXISTS social_posts (
			id VARCHAR(64) PRIMARY KEY,
			autor_id VARCHAR(64) NOT NULL DEFAULT '',
			autor_nombre VARCHAR(140) NOT NULL,
			autor_rol VARCHAR(30) NOT NULL DEFAULT 'POSTOR',
			contenido TEXT NOT NULL,
			imagen_url TEXT NOT NULL DEFAULT '',
			subasta_id VARCHAR(64) NOT NULL DEFAULT '',
			etiqueta VARCHAR(50) NOT NULL DEFAULT 'COMUNIDAD',
			likes_count INT NOT NULL DEFAULT 0,
			created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP
		);
		CREATE INDEX IF NOT EXISTS idx_social_posts_created_at ON social_posts(created_at DESC);

		CREATE TABLE IF NOT EXISTS social_comments (
			id VARCHAR(64) PRIMARY KEY,
			post_id VARCHAR(64) NOT NULL REFERENCES social_posts(id) ON DELETE CASCADE,
			autor_nombre VARCHAR(140) NOT NULL,
			comentario TEXT NOT NULL,
			created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP
		);
		CREATE INDEX IF NOT EXISTS idx_social_comments_post_id ON social_comments(post_id, created_at ASC);

		CREATE TABLE IF NOT EXISTS sala_mensajes (
			id VARCHAR(64) PRIMARY KEY,
			subasta_id VARCHAR(64) NOT NULL,
			autor_etiqueta VARCHAR(80) NOT NULL,
			tipo VARCHAR(20) NOT NULL DEFAULT 'CHAT',
			mensaje VARCHAR(400) NOT NULL,
			created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP
		);
		CREATE INDEX IF NOT EXISTS idx_sala_mensajes_subasta ON sala_mensajes(subasta_id, created_at DESC);

		INSERT INTO social_posts (id, autor_id, autor_nombre, autor_rol, contenido, subasta_id, etiqueta, likes_count, created_at)
		VALUES
			('soc_seed_01', 'usr_admin_root', 'Casa Aureum • Curaduría', 'MARTILLERO',
			 'Acabamos de completar la inspección técnica del lote principal en exhibición. Pueden revisar el cronograma oficial y activar su recordatorio antes del inicio de pujas.',
			 'SUB-2026-001', 'ADELANTO DE LOTE', 18, CURRENT_TIMESTAMP - INTERVAL '2 hours'),
			('soc_seed_02', 'usr_seed_coleccion', 'Valeria Montes • Coleccionista', 'VENDEDOR',
			 'Esta semana consignaremos piezas de alta relojería suiza con estuche y certificado original. ¿Qué modelos clásicos les gustaría ver en el próximo cronograma?',
			 '', 'COLECCIONISMO', 12, CURRENT_TIMESTAMP - INTERVAL '5 hours'),
			('soc_seed_03', 'usr_seed_guia', 'Dr. Carlos Mendoza • Martillero', 'MARTILLERO',
			 'Consejo para nuevos participantes: recuerden que si entra una oferta en los últimos 15 segundos, el reloj suma automáticamente +30 segundos para que todos compitan en igualdad.',
			 'SUB-2026-001', 'CONSEJO EN SALA', 25, CURRENT_TIMESTAMP - INTERVAL '1 day')
		ON CONFLICT (id) DO NOTHING;
	`
	if _, err := pool.Exec(ctx, ddl); err != nil {
		return fmt.Errorf("ensure schema migrations: %w", err)
	}
	return nil
}
