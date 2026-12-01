package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func runCheck() error {
	targets, err := parseTargets(env("TARGETS", ""))
	if err != nil {
		return err
	}
	timeout, err := envDuration("CHECK_TIMEOUT", 5*time.Second)
	if err != nil {
		return err
	}
	interval, err := envDuration("CHECK_INTERVAL", 0) // 0 = เช็ครอบเดียวแล้วจบ
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	pool, err := newPool(ctx)
	if err != nil {
		return err
	}
	defer pool.Close()

	// รอบเดียว: ลองต่อ db 10 ครั้ง (ประมาณ 30 วิ) ถ้าไม่ได้ ให้จบด้วย error (ให้คนเรียกไปลองใหม่เอง)
	// วนไม่จบ: รอ db ไปเรื่อยๆ
	maxTries := 10
	if interval > 0 {
		maxTries = 0
	}
	if err := ensureSchema(ctx, pool, maxTries); err != nil {
		return err
	}

	client := &http.Client{Timeout: timeout}
	slog.Info("checker start", "targets", targets, "timeout", timeout.String(),
		"interval", interval.String(), "version", version)

	for {
		if err := checkAll(ctx, pool, client, targets); err != nil {
			return err
		}
		if interval == 0 {
			return nil
		}
		select {
		case <-ctx.Done():
			slog.Info("SIGTERM received, stop checking")
			return nil
		case <-time.After(interval):
		}
	}
}

// parseTargets แยก "https://a.com, https://b.com" เป็นรายการ และเช็คว่าเป็น URL ที่ใช้ได้
func parseTargets(s string) ([]string, error) {
	var out []string
	for _, t := range strings.Split(s, ",") {
		t = strings.TrimSpace(t)
		if t == "" {
			continue
		}
		u, err := url.Parse(t)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return nil, fmt.Errorf("bad target %q: must start with http:// or https://", t)
		}
		out = append(out, t)
	}
	if len(out) == 0 {
		return nil, errors.New("TARGETS is empty (example: TARGETS=https://example.com,https://go.dev)")
	}
	return out, nil
}

// checkAll เช็คทุกเว็บ 1 รอบ แล้วบันทึกผล
// เว็บล่ม ไม่ใช่ error ของโปรแกรม (เป็นแค่ผลการเช็ค) แต่ถ้าบันทึกลง db ไม่ได้ ถือว่า error
func checkAll(ctx context.Context, pool *pgxpool.Pool, client *http.Client, targets []string) error {
	down := 0
	for _, t := range targets {
		if ctx.Err() != nil {
			return nil // ได้ SIGTERM ระหว่างรอบ: หยุดเงียบๆ
		}

		c := checkOne(ctx, client, t)
		if !c.OK {
			down++
		}

		_, err := pool.Exec(ctx,
			`INSERT INTO checks (target, ok, status_code, latency_ms, error) VALUES ($1, $2, $3, $4, $5)`,
			c.Target, c.OK, c.StatusCode, c.LatencyMs, c.Error)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return fmt.Errorf("save result: %w", err)
		}
		slog.Info("checked", "target", c.Target, "ok", c.OK, "status", c.StatusCode,
			"latency_ms", c.LatencyMs, "error", c.Error)
	}
	slog.Info("round done", "total", len(targets), "down", down)
	return nil
}

// checkOne เปิดเว็บ 1 ครั้ง วัดเวลา แล้วดู status code
func checkOne(ctx context.Context, client *http.Client, target string) check {
	c := check{Target: target}
	start := time.Now()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err == nil {
		req.Header.Set("User-Agent", "uptime-checker/"+version)

		var resp *http.Response
		resp, err = client.Do(req)
		if err == nil {
			// ไม่สนเนื้อหา อ่านทิ้งนิดหน่อยแล้วปิด
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
			resp.Body.Close()

			code := resp.StatusCode
			c.StatusCode = &code
			c.OK = code < 400 // 2xx, 3xx = ปกติ / 4xx, 5xx = มีปัญหา
		}
	}

	c.LatencyMs = int(time.Since(start).Milliseconds())
	if err != nil {
		msg := err.Error()
		if len(msg) > 300 {
			msg = msg[:300]
		}
		c.Error = &msg
	}
	return c
}
