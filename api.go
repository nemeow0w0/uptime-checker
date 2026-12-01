package main

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// check = ผลการเช็คเว็บ 1 ครั้ง (1 แถวในตาราง checks)
type check struct {
	Target     string    `json:"target"`
	OK         bool      `json:"ok"`
	StatusCode *int      `json:"statusCode"` // nil = เว็บไม่ตอบเลย
	LatencyMs  int       `json:"latencyMs"`
	Error      *string   `json:"error"` // nil = ไม่มี error
	CheckedAt  time.Time `json:"checkedAt"`
}

type api struct {
	pool     *pgxpool.Pool
	hostname string
	ready    atomic.Bool // true เมื่อสร้างตารางเสร็จแล้ว
}

func runAPI() error {
	port := env("PORT", "8090")

	// ctx จะถูกยกเลิกเมื่อได้รับ SIGTERM (docker stop / K8s) หรือ Ctrl+C
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	pool, err := newPool(ctx)
	if err != nil {
		return err
	}
	defer pool.Close()

	hostname, _ := os.Hostname()
	a := &api{pool: pool, hostname: hostname}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", a.root)
	mux.HandleFunc("GET /health", a.health)
	mux.HandleFunc("GET /status", a.status)
	mux.HandleFunc("GET /checks", a.checks)

	srv := &http.Server{
		Addr:              ":" + port, // รับจากทุก network ทั้ง IPv4 และ IPv6
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second, // กันคนเปิด connection ค้างไว้เฉยๆ
	}

	// เปิด port ก่อน แม้ db ยังไม่พร้อม (/health จะตอบ 503 จนกว่า db พร้อม)
	errCh := make(chan error, 1)
	go func() {
		slog.Info("api listening", "addr", srv.Addr, "version", version)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()

	// สร้างตารางอยู่เบื้องหลัง ลองไปเรื่อยๆ จนกว่า db พร้อม
	go func() {
		if err := ensureSchema(ctx, pool, 0); err == nil {
			a.ready.Store(true)
		}
	}()

	select {
	case err := <-errCh:
		return err // เปิด port ไม่ได้ เช่น port ถูกใช้อยู่แล้ว
	case <-ctx.Done():
	}

	// ได้ SIGTERM: เลิกรับ request ใหม่ รอตัวที่ค้างอยู่ให้เสร็จ (ไม่เกิน 10 วิ) แล้วปิด
	slog.Info("SIGTERM received, shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return srv.Shutdown(shutdownCtx)
}

// GET / : บอกว่าเป็น service อะไร เวอร์ชันไหน และ container/pod ไหนตอบ
func (a *api) root(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{
		"service":  "uptime-checker",
		"version":  version,
		"hostname": a.hostname,
	})
}

// GET /health : พร้อมรับงานไหม (สร้างตารางเสร็จแล้ว และต่อ db ได้)
func (a *api) health(w http.ResponseWriter, r *http.Request) {
	if !a.ready.Load() {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"status": "starting"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if err := a.pool.Ping(ctx); err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"status": "db down"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// GET /status : ผลล่าสุดของแต่ละเว็บ
func (a *api) status(w http.ResponseWriter, r *http.Request) {
	rows, err := a.pool.Query(r.Context(), `
		SELECT DISTINCT ON (target) target, ok, status_code, latency_ms, error, checked_at
		FROM checks
		ORDER BY target, checked_at DESC`)
	writeChecks(w, rows, err)
}

// GET /checks?limit=50&target=https://example.com : ประวัติการเช็ค (ใหม่สุดก่อน)
func (a *api) checks(w http.ResponseWriter, r *http.Request) {
	limit := 50
	if v := r.URL.Query().Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 500 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "limit must be 1-500"})
			return
		}
		limit = n
	}
	target := r.URL.Query().Get("target") // ไม่ใส่ = ทุกเว็บ

	// $1, $2 = ส่งค่าแยกจาก SQL (กัน SQL injection)
	rows, err := a.pool.Query(r.Context(), `
		SELECT target, ok, status_code, latency_ms, error, checked_at
		FROM checks
		WHERE $1::text = '' OR target = $1
		ORDER BY checked_at DESC
		LIMIT $2`, target, limit)
	writeChecks(w, rows, err)
}

// writeChecks แปลงผล query เป็น JSON
func writeChecks(w http.ResponseWriter, rows pgx.Rows, err error) {
	var list []check
	if err == nil {
		list, err = pgx.CollectRows(rows, pgx.RowToStructByPos[check])
	}
	if err != nil {
		slog.Error("db query", "err", err)
		// ไม่ส่งรายละเอียด error ให้คนนอกเห็น (อาจมีข้อมูลภายในของระบบ) ดูได้ใน log แทน
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "db error"})
		return
	}
	if list == nil {
		list = []check{} // ตอบ [] แทน null
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": list})
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}
