// uptime-checker: เช็คว่าเว็บที่กำหนดยังเปิดได้ไหม แล้วเก็บผลลง Postgres
//
// โปรแกรมเดียว ทำได้หลายอย่าง เลือกด้วยคำแรกที่ส่งให้:
//
//	uptime-checker api      รัน HTTP API (รันค้างตลอด)
//	uptime-checker check    เช็คเว็บใน TARGETS 1 รอบแล้วจบ (ถ้าตั้ง CHECK_INTERVAL จะวนเช็คไม่จบ)
//	uptime-checker health   ถาม /health ของ api ที่รันอยู่ในเครื่องเดียวกัน (exit 0 = ปกติ)
//	uptime-checker version  แสดงเวอร์ชัน
package main

import (
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"time"
)

// version ใส่ค่าได้ตอน build: go build -ldflags "-X main.version=abc123"
var version = "dev"

func main() {
	// log เป็น JSON บรรทัดละ 1 เหตุการณ์ (เครื่องมือเก็บ log อ่านง่าย)
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))

	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}

	var err error
	switch os.Args[1] {
	case "api":
		err = runAPI()
	case "check":
		err = runCheck()
	case "health":
		err = runHealth()
	case "version":
		fmt.Println(version)
	default:
		usage()
		os.Exit(2)
	}

	if err != nil {
		slog.Error("exit with error", "cmd", os.Args[1], "err", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, "usage: uptime-checker <api|check|health|version>")
}

// runHealth ถาม /health ของ api ที่รันอยู่ในเครื่องเดียวกัน
// ตอบ 200 = exit 0, อย่างอื่น = exit 1
func runHealth() error {
	url := "http://127.0.0.1:" + env("PORT", "8090") + "/health"
	client := &http.Client{Timeout: 2 * time.Second}

	resp, err := client.Get(url)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s returned %d", url, resp.StatusCode)
	}
	return nil
}

// env อ่านค่า env ถ้าไม่ได้ตั้งไว้ ใช้ค่า def แทน
func env(key, def string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return def
}

// envDuration อ่าน env ที่เป็นระยะเวลา เช่น "5s", "1m"
func envDuration(key string, def time.Duration) (time.Duration, error) {
	v := env(key, "")
	if v == "" {
		return def, nil
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		return 0, fmt.Errorf("%s=%q is not a duration (example: 30s, 5m): %w", key, v, err)
	}
	return d, nil
}
