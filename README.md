# uptime-checker

เช็คว่าเว็บที่กำหนดไว้ยังเปิดได้อยู่ไหม แล้วเก็บผลไว้ใน PostgreSQL ให้ดูย้อนหลังผ่าน API
เขียนด้วย Go (ใช้ standard library + [pgx](https://github.com/jackc/pgx) สำหรับต่อ Postgres)

```
 checker ──GET──▶ https://example.com ...      (every N seconds / every CronJob run)
    │
    └──INSERT──▶ Postgres (table: checks) ◀──SELECT── api ◀── you: /status, /checks
```

## คำสั่ง

โปรแกรมเดียว ทำงานคนละแบบตามคำแรกที่ส่งให้:

| คำสั่ง | ทำอะไร | รันแบบไหน |
|---|---|---|
| `uptime-checker api` | เปิด HTTP API | รันค้างตลอด |
| `uptime-checker check` | เช็คทุกเว็บใน `TARGETS` 1 รอบ บันทึกผล แล้วจบ | รันครั้งเดียวจบ (ถ้าตั้ง `CHECK_INTERVAL` จะวนเช็คไม่จบ) |
| `uptime-checker health` | ถาม `/health` ของ api ที่รันอยู่ในเครื่องเดียวกัน ตอบ 200 = exit 0 | ใช้กับ healthcheck ใน image ที่ไม่มี `wget` หรือ `curl` |
| `uptime-checker version` | แสดงเวอร์ชัน | - |

## การตั้งค่า (environment variables)

| ตัวแปร | ใช้กับ | ค่าเริ่มต้น | ความหมาย |
|---|---|---|---|
| `PORT` | api, health | `8090` | port ของ API (รับจากทุก network ทั้ง IPv4 และ IPv6) |
| `PGHOST` `PGPORT` `PGUSER` `PGPASSWORD` `PGDATABASE` | api, check | - | ต่อ Postgres (pgx อ่านค่าเหล่านี้เอง) |
| `TARGETS` | check | - (**ต้องตั้ง**) | เว็บที่จะเช็ค คั่นด้วย `,` เช่น `https://example.com,https://go.dev` |
| `CHECK_TIMEOUT` | check | `5s` | รอเว็บตอบนานสุดเท่าไร |
| `CHECK_INTERVAL` | check | (ว่าง) | ว่าง = เช็ครอบเดียวแล้วจบ, ตั้งเช่น `60s` = วนเช็คทุก 60 วิไม่จบ |

## API

| Method | Path | ตอบอะไร |
|---|---|---|
| `GET` | `/` | `service`, `version` และ `hostname` (container/pod ที่ตอบ) |
| `GET` | `/health` | `200 {"status":"ok"}` / `503 {"status":"starting"}` (ยังสร้างตารางไม่เสร็จ) / `503 {"status":"db down"}` |
| `GET` | `/status` | ผลล่าสุดของแต่ละเว็บ |
| `GET` | `/checks?limit=50&target=<url>` | ประวัติ ใหม่สุดก่อน (`limit` 1–500, ไม่ใส่ `target` = ทุกเว็บ) |

ตัวอย่าง `/status`:

```json
{
  "data": [
    { "target": "https://example.com", "ok": true, "statusCode": 200, "latencyMs": 312, "error": null, "checkedAt": "2026-12-02T03:00:01Z" },
    { "target": "https://nothing.invalid", "ok": false, "statusCode": null, "latencyMs": 15, "error": "Get \"https://nothing.invalid\": dial tcp: lookup nothing.invalid ...", "checkedAt": "2026-12-02T03:00:01Z" }
  ]
}
```

`ok` เป็น `true` เมื่อ status code ต่ำกว่า 400 ถ้าเว็บไม่ตอบเลย (DNS ไม่เจอ, timeout, ต่อไม่ได้) `statusCode` จะเป็น `null` และมีข้อความใน `error` แทน

## ฐานข้อมูล

ทั้ง api และ check สร้างตารางให้เองถ้ายังไม่มี ไม่ต้องสร้างเอง

| column | ชนิด | ความหมาย |
|---|---|---|
| `id` | bigserial | เลขลำดับ |
| `target` | text | URL ที่เช็ค |
| `ok` | boolean | ใช้งานได้ไหม |
| `status_code` | int (null ได้) | HTTP status |
| `latency_ms` | int | ใช้เวลาเท่าไร (ms) |
| `error` | text (null ได้) | ข้อความ error ถ้าเว็บไม่ตอบ |
| `checked_at` | timestamptz | เวลาที่เช็ค |

## พฤติกรรมที่ควรรู้

- **api เปิด port ก่อน แล้วค่อยรอ db** ระหว่างนั้น `/health` จะตอบ 503 จนกว่าจะพร้อม
- **check แบบรอบเดียว** จะลองต่อ db ประมาณ 30 วิ ถ้าไม่ได้จะจบด้วย exit code 1 (ให้คนที่สั่งรันไปลองใหม่เอง) **แบบวน** จะรอ db ไปเรื่อยๆ
- **เว็บล่มไม่ใช่ error ของโปรแกรม** check ยังจบด้วย exit 0 เพราะเว็บล่มเป็นแค่ผลการเช็ค แต่ถ้าบันทึกลง db ไม่ได้ จะจบด้วย exit 1
- **SIGTERM** ทั้ง api และ check ปิดตัวเองเรียบร้อย ไม่ต้องรอโดน kill
- **log** เป็น JSON บรรทัดละ 1 เหตุการณ์ ออกทาง stdout
- **ไม่เขียนไฟล์ลง disk เลย**

## Build

```bash
go build -o uptime-checker .
```

ใส่เวอร์ชันตอน build ได้ (แสดงใน `GET /` และ `uptime-checker version`):

```bash
go build -ldflags "-X main.version=<commit sha>" -o uptime-checker .
```
------------------------------------