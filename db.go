package main

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// newPool สร้าง pool สำหรับต่อ Postgres
// ส่ง connection string ว่างไว้: pgx จะอ่าน PGHOST, PGPORT, PGUSER, PGPASSWORD, PGDATABASE จาก env เอง
// pool จะยังไม่ต่อ db จริงจนกว่าจะมี query แรก (db ยังไม่พร้อมตอนเริ่ม ก็ไม่ error)
func newPool(ctx context.Context) (*pgxpool.Pool, error) {
	cfg, err := pgxpool.ParseConfig("")
	if err != nil {
		return nil, fmt.Errorf("read PG* env: %w", err)
	}
	cfg.ConnConfig.ConnectTimeout = 3 * time.Second // ต่อไม่ได้ใน 3 วิ = error (ไม่ค้าง)
	cfg.MaxConns = 5
	return pgxpool.NewWithConfig(ctx, cfg)
}

// เลขอะไรก็ได้ ใช้เป็นกุญแจ ไม่ให้หลายโปรแกรมสร้างตารางพร้อมกัน
const schemaLockID = 7270

var schema = []string{
	`CREATE TABLE IF NOT EXISTS checks (
		id          bigserial   PRIMARY KEY,
		target      text        NOT NULL,
		ok          boolean     NOT NULL,
		status_code int,
		latency_ms  int         NOT NULL,
		error       text,
		checked_at  timestamptz NOT NULL DEFAULT now()
	)`,
	`CREATE INDEX IF NOT EXISTS checks_target_time ON checks (target, checked_at DESC)`,
}

// ensureSchema สร้างตาราง (ถ้ายังไม่มี) ลองใหม่ทุก 3 วิจนกว่า db จะพร้อม
// maxTries = 0 คือลองไปเรื่อยๆ ไม่จำกัดจำนวนครั้ง
func ensureSchema(ctx context.Context, pool *pgxpool.Pool, maxTries int) error {
	for try := 1; ; try++ {
		err := createSchema(ctx, pool)
		if err == nil {
			slog.Info("db ready")
			return nil
		}
		if maxTries > 0 && try >= maxTries {
			return fmt.Errorf("db not ready after %d tries: %w", try, err)
		}
		slog.Warn("db not ready, retry in 3s", "try", try, "err", err)

		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(3 * time.Second):
		}
	}
}

func createSchema(ctx context.Context, pool *pgxpool.Pool) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx) // ถ้า Commit สำเร็จไปแล้ว บรรทัดนี้จะไม่ทำอะไร

	// api หลายตัวกับ checker อาจเริ่มพร้อมกัน: ล็อกไว้ ให้สร้างตารางได้ทีละตัว
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", schemaLockID); err != nil {
		return err
	}
	for _, stmt := range schema {
		if _, err := tx.Exec(ctx, stmt); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}
