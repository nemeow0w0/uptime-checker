# uptime-checker

เช็คว่าเว็บที่ตั้งไว้ยังเปิดได้ไหม เก็บผลลง PostgreSQL แล้วดูย้อนหลังผ่าน API

เขียนด้วย Go + [pgx](https://github.com/jackc/pgx) เป็นโปรเจกต์ฝึก DevSecOps ตั้งแต่ Docker, CI, Kubernetes (k3s), NetworkPolicy ไปจนถึง backup

```
checker ──GET──> เว็บใน TARGETS
   └──INSERT──> PostgreSQL <──SELECT── api <── /status, /checks
```

## ใช้งาน

โปรแกรมเดียว มี 4 คำสั่ง

- `api` เปิด HTTP API (เป็นคำสั่งเริ่มต้นของ image)
- `check` เช็คทุกเว็บ 1 รอบแล้วจบ ถ้าตั้ง `CHECK_INTERVAL` ไว้จะวนเช็คไปเรื่อยๆ
- `health` เรียก `/health` ของ api ในเครื่องเดียวกัน ใช้แทน curl เพราะ image ไม่มี shell
- `version` บอก commit ที่ใช้ build

ตั้งค่าผ่าน env

| ตัวแปร | ค่าเริ่มต้น | หมายเหตุ |
|---|---|---|
| `PORT` | `8090` | |
| `PGHOST` `PGUSER` `PGDATABASE` `PGPASSWORD` | - | ชื่อมาตรฐานที่ pgx อ่านเอง |
| `TARGETS` | - | ต้องใส่ คั่นแต่ละเว็บด้วย `,` |
| `CHECK_TIMEOUT` | `5s` | |
| `CHECK_INTERVAL` | ว่าง | ว่าง = เช็ครอบเดียว ถ้าใส่ต้องมีหน่วยด้วย เช่น `60s` |

API

| Path | ตอบอะไร |
|---|---|
| `GET /` | service, version, hostname |
| `GET /health` | `200` หรือ `503` (ยังสร้างตารางไม่เสร็จ / db ล่ม) |
| `GET /status` | ผลล่าสุดของแต่ละเว็บ |
| `GET /checks?limit=50&target=<url>` | ประวัติ เรียงจากใหม่สุด (limit 1-500) |

```json
{"data":[{"target":"https://example.com","ok":true,"statusCode":200,"latencyMs":163,"error":null,"checkedAt":"2026-12-02T09:10:43Z"}]}
```

`ok` เป็น true เมื่อ status ต่ำกว่า 400 ถ้าเว็บไม่ตอบเลย (DNS ไม่เจอ, timeout) `statusCode` จะเป็น null และมีสาเหตุอยู่ใน `error`

เรื่องที่ควรรู้
- api เปิด port ก่อนแล้วค่อยต่อ db (ลองใหม่ทุก 3 วิ) ระหว่างรอ `/health` จะตอบ 503 พอ db พร้อมก็หายเอง
- เว็บล่มไม่นับเป็น error ของโปรแกรม `check` ยังจบด้วย exit 0 จะได้ exit 1 ก็ต่อเมื่อบันทึกลง db ไม่ได้
- แอปไม่เขียนไฟล์ลง disk เลย จึงใช้ root filesystem แบบอ่านอย่างเดียวได้

## Image

multi-stage: build ด้วย `golang:1.27.4-alpine3.23` แล้ว copy แค่ binary ไปใส่ `distroless/static-debian13:nonroot` (ปักด้วย digest)

ขนาดดาวน์โหลดประมาณ 9.5 MB รันด้วย user 65532 ไม่มี shell และฝังเลข commit ไว้ใน binary ด้วย `-ldflags "-X main.version=..."`

## รันด้วย Docker Compose

```bash
git clone https://github.com/nemeow0w0/uptime-checker.git && cd uptime-checker
(umask 077 && echo "PG_PASS=$(openssl rand -base64 32)" > .env)
```

```bash
sudo docker compose up -d
curl http://127.0.0.1:8090/status
```

- db ไม่เปิด port ออกมา ส่วน api เปิดแค่ `127.0.0.1:8090` และ checker วนเช็คทุก 60 วิ
- image ดึงจาก GHCR (ปักด้วย digest) ไม่ต้อง build เอง
- `down` แล้วข้อมูลยังอยู่ใน volume `pgdata` แต่ถ้าใส่ `-v` ข้อมูลจะหายหมด

## CI

push เข้า `main` แล้วจะทำตามลำดับ: Gitleaks → build → Trivy (เจอ HIGH/CRITICAL = fail) → SBOM (CycloneDX เก็บไว้ใน Artifacts) → push ขึ้น GHCR

- ถ้าแก้แค่ README จะไม่รัน
- action ทุกตัวปักด้วย commit SHA ก่อนใช้ SHA ใหม่ให้เช็คก่อนว่ามีอยู่จริงด้วย `git ls-remote --tags <repo>`

## รันบน Kubernetes (k3s)

ใน `k8s/` มี namespace (Pod Security `restricted`), db (PVC + AppArmor profile ของตัวเอง), api 2 ตัว, checker (CronJob ทุก 5 นาที), NetworkPolicy ทั้งขาเข้าและขาออก และ ServiceAccount `deployer` ที่มีสิทธิ์น้อยที่สุด

ติดตั้งตามลำดับนี้

```bash
sudo cp k8s/apparmor/uptime-db /etc/apparmor.d/uptime-db && sudo apparmor_parser -r /etc/apparmor.d/uptime-db
```

```bash
kubectl apply -f k8s/namespace.yaml
kubectl create secret generic uptime-db -n uptime --from-literal=PG_PASS="$(openssl rand -base64 24)"
kubectl apply -f k8s/
kubectl get pods -n uptime
```

ทดสอบ: เปิด `kubectl port-forward svc/api 8090:8090 -n uptime` ค้างไว้ แล้วอีกหน้าต่างหนึ่งใช้ `curl http://127.0.0.1:8090/status` ถ้าไม่อยากรอรอบ 5 นาทีให้สั่ง checker เองด้วย `kubectl create job --from=cronjob/checker manual-1 -n uptime`

ใครคุยกับใครได้
- ขาเข้า: db รับจาก api กับ checker เท่านั้น ส่วน api รับที่ 8090
- ขาออก: api ไปได้แค่ db + DNS ส่วน checker ไปได้ db + DNS + internet พอร์ต 443 แต่ห้ามไป IP ภายในกับ `169.254.0.0/16` (กัน SSRF ไปขอกุญแจจาก metadata ของ cloud) ส่วน db ออกไปไหนไม่ได้เลย

image ไม่มี shell จึงใช้ `kubectl exec` ไม่ได้ ถ้าต้องการเข้าไปดูข้างในให้ใช้ `kubectl debug -it <pod> -n uptime --image=busybox:1.37 --target=api --profile=restricted`

อัปเดตเวอร์ชัน: push แล้วรอ CI → เอา digest ใหม่ไปแก้ใน `k8s/api.yaml` และ `k8s/checker.yaml` → บน lab01 รัน `git pull` แล้ว `kubectl apply -f k8s/`

## Backup / Restore

`./scripts/backup-db.sh` จะได้ไฟล์ `~/backups/uptime/uptime-<เวลา>.sql.gz` (สิทธิ์ 600) และลบไฟล์ที่เก่ากว่า `KEEP_DAYS` (ค่าเริ่มต้น 7 วัน)

สคริปต์ใช้ `set -o pipefail` และเขียนลงไฟล์ `.part` → ตรวจด้วย `gzip -t` → ค่อย `mv` เป็นชื่อจริง จะได้ไม่มีไฟล์เสียที่ดูเหมือน backup สำเร็จ

ซ้อม restore ลง db แยก (ไม่แตะข้อมูลจริง)

```bash
latest=$(ls -1t ~/backups/uptime/uptime-*.sql.gz | head -1)
kubectl exec deploy/db -n uptime -- psql -U uptime -d postgres -c "CREATE DATABASE uptime_restore"
zcat "$latest" | kubectl exec -i deploy/db -n uptime -- psql -U uptime -d uptime_restore -v ON_ERROR_STOP=1 -q
kubectl exec deploy/db -n uptime -- psql -U uptime -d uptime_restore -tAc "SELECT count(*) FROM checks"
```

- ต้องมี `-i` ถ้าไม่ใส่จะได้ exit 0 ทั้งที่ไม่มีข้อมูลเข้าไปเลย
- ซ้อมแล้วได้ 368 แถว ตรงกับของจริง ใช้เวลา 0.135 วิ เสร็จแล้วลบ `uptime_restore` ทิ้ง

ยังเหลือ 2 เรื่อง
- backup ยังอยู่เครื่องเดียวกับ db ถ้าเครื่องพังก็หายไปด้วยกัน
- ยังไม่ได้ซ้อมกู้ทับของจริง ถ้าจะกู้ต้องลด api เป็น 0 และหยุด CronJob ก่อน

## ความปลอดภัย

- API ไม่มีระบบยืนยันตัวตน ห้ามเปิดออก internet
- รหัส db ไม่อยู่ใน Git: compose ใช้ `.env` (สิทธิ์ 600) ส่วน K8s ใช้ Secret ที่สร้างด้วย `openssl` บนเครื่อง
- K8s: Pod Security `restricted`, root filesystem อ่านอย่างเดียว, ตัด capabilities ทั้งหมด, ไม่มี token ของ K8s ใน pod, มี resource limits และ NetworkPolicy ทั้งขาเข้าและขาออก
- SQL ใช้ parameter และไม่ส่ง error ของ db ให้คนนอกเห็น

## เจออะไรมาบ้าง

- **AppArmor:** Postgres ค้างตอนเริ่มครั้งแรก ทั้งที่ pod ขึ้น `1/1` สาเหตุคือ kernel เรียงชื่อใน label ตามตัวอักษร (`unconfined//&uptime-db`) กฎที่ copy มาเลยไม่ตรง วิธีหาคือดูค่า `peer=` จาก `journalctl -k | grep DENIED`
- **initdb ไม่รันซ้ำ:** แก้ AppArmor แล้วก็ยังไม่มี database เพราะใน PVC มีไฟล์ของรอบแรกอยู่แล้ว ต้องลบ PVC แล้วสร้างใหม่ (ทำได้เพราะยังไม่มีข้อมูล)
- **healthcheck ใน compose:** `CMD-SHELL` ใช้ไม่ได้เพราะไม่มี `/bin/sh` เปลี่ยนไปใช้ `["CMD", "/services/uptime-checker", "health"]`
- **NetworkPolicy ของ k3s:** ตอบกลับเป็น `connection refused` ไม่ใช่ timeout และ pod ใหม่อาจโดนปฏิเสธช่วงแรกก่อนกฎจะอัปเดต
- **backup 20 byte แต่ exit 0:** pipe ได้ exit code ของคำสั่งสุดท้าย (`gzip`) แก้ด้วย `set -o pipefail`
- **สคริปต์ขึ้น Permission denied หลัง pull:** ไฟล์ที่ commit จาก Windows เป็น `100644` แก้ด้วย `git add --chmod=+x`
