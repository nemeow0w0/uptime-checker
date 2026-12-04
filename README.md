# uptime-checker

เช็คว่าเว็บที่กำหนดไว้ยังเปิดได้อยู่ไหม เก็บผลไว้ใน PostgreSQL แล้วให้ดูย้อนหลังผ่าน API
เขียนด้วย Go (standard library + [pgx](https://github.com/jackc/pgx)) รันได้ทั้ง Docker Compose และ Kubernetes (k3s)
มี CI ที่สแกนความปลอดภัยและสร้าง SBOM ก่อน push image

## ภาพรวม

**app ทำงานยังไง**

```
 checker ──GET──> https://example.com ...   (every 60s in compose / every 5 min by CronJob in K8s)
    │
    └──INSERT──> PostgreSQL (table: checks) <──SELECT── api <── you: /status, /checks
```

**ของไปถึงเครื่องที่รันยังไง**

```
 Windows                 GitHub                                  lab01 (Ubuntu + k3s)
 ┌─────────────┐  push  ┌──────────────────────────────┐  pull  ┌──────────────────────────────┐
 │ edit code   │ ─────> │ GitHub Actions (CI)          │ ─────> │ namespace: uptime            │
 │ git commit  │        │ gitleaks -> build -> trivy   │ image  │  api x2, db, CronJob checker │
 └─────────────┘        │ -> SBOM -> push to GHCR      │        │  NetworkPolicy in + out      │
                        └──────────────────────────────┘        └──────────────────────────────┘
```

กฎของโปรเจกต์: **แก้ไฟล์ commit และ push จาก Windows เท่านั้น** ส่วน lab01 ทำแค่ `git pull` แล้วรัน

## สารบัญ

- [คำสั่ง](#คำสั่ง)
- [การตั้งค่า](#การตั้งค่า)
- [API](#api)
- [ฐานข้อมูล](#ฐานข้อมูล)
- [พฤติกรรมที่ควรรู้](#พฤติกรรมที่ควรรู้)
- [Image](#image)
- [รันด้วย Docker Compose](#รันด้วย-docker-compose)
- [CI](#ci)
- [รันบน Kubernetes](#รันบน-kubernetes)
- [การทดสอบ (ผลจริง)](#การทดสอบ-ผลจริง)
- [ปัญหาที่เคยเจอ](#ปัญหาที่เคยเจอ)
- [ความปลอดภัย](#ความปลอดภัย)
- [รันแบบไม่ใช้ Docker](#รันแบบไม่ใช้-docker)
- [โครงสร้างโปรเจกต์](#โครงสร้างโปรเจกต์)

## คำสั่ง

โปรแกรมเดียว ทำงานคนละแบบตามคำแรกที่ส่งให้:

| คำสั่ง | ทำอะไร | รันแบบไหน |
|---|---|---|
| `uptime-checker api` | เปิด HTTP API | รันค้างตลอด |
| `uptime-checker check` | เช็คทุกเว็บใน `TARGETS` 1 รอบ บันทึกผล แล้วจบ | รันครั้งเดียวจบ (ถ้าตั้ง `CHECK_INTERVAL` จะวนเช็คไม่จบ) |
| `uptime-checker health` | ถาม `/health` ของ api ที่รันอยู่ในเครื่องเดียวกัน ตอบ 200 = exit 0 | ใช้ทำ healthcheck ใน image ที่ไม่มี `wget` หรือ `curl` |
| `uptime-checker version` | แสดงเวอร์ชัน (commit sha) | - |

ใน image คำสั่งเริ่มต้นคือ `api` ถ้าจะใช้งานอื่นให้ส่งคำสั่งต่อท้าย เช่น `docker run --rm IMAGE version`

## การตั้งค่า

แอปอ่านค่าทั้งหมดจาก environment variable

| ตัวแปร | ใช้กับ | ค่าเริ่มต้น | ค่าที่ใช้จริง | ความหมาย |
|---|---|---|---|---|
| `PORT` | api, health | `8090` | `8090` | port ของ API (รับจากทุก network ทั้ง IPv4 และ IPv6) |
| `PGHOST` | api, check | - | `db` | ชื่อเครื่อง db |
| `PGUSER` / `PGDATABASE` | api, check | - | `uptime` | user และชื่อฐานข้อมูล |
| `PGPASSWORD` | api, check | - | `.env` (compose) / Secret `uptime-db` (K8s) | รหัสผ่าน db **ห้ามเขียนลงไฟล์ที่อยู่ใน Git** |
| `TARGETS` | check | - (**ต้องตั้ง**) | `https://example.com,https://nothing.invalid` | เว็บที่จะเช็ค คั่นด้วย `,` |
| `CHECK_TIMEOUT` | check | `5s` | `5s` | รอเว็บตอบนานสุดเท่าไร |
| `CHECK_INTERVAL` | check | (ว่าง) | `60s` (compose) / ว่าง (K8s) | ว่าง = เช็ครอบเดียวแล้วจบ, `60s` = วนเช็คทุก 60 วิ ต้องมีหน่วยเสมอ (`60` เฉยๆ ใช้ไม่ได้) |

ตัวแปร `PG*` เป็นชื่อมาตรฐานที่ pgx อ่านเอง

`https://nothing.invalid` ใส่ไว้ตั้งใจให้ล่ม (โดเมน `.invalid` ไม่มีอยู่จริง) เพื่อดูว่าเว็บที่ล่มถูกบันทึกถูกต้อง

## API

Base URL ขึ้นกับวิธีที่รัน:

| วิธีรัน | Base URL |
|---|---|
| Docker Compose | `http://127.0.0.1:8090` |
| Kubernetes (ผ่าน port-forward) | `http://127.0.0.1:8090` (หรือ port ที่เลือกตอน port-forward) |

| Method | Path | ตอบอะไร |
|---|---|---|
| `GET` | `/` | `service`, `version` และ `hostname` (container หรือ pod ที่ตอบ) |
| `GET` | `/health` | `200 {"status":"ok"}` / `503 {"status":"starting"}` (ยังสร้างตารางไม่เสร็จ) / `503 {"status":"db down"}` |
| `GET` | `/status` | ผลล่าสุดของแต่ละเว็บ |
| `GET` | `/checks?limit=50&target=<url>` | ประวัติ ใหม่สุดก่อน (`limit` 1–500, ไม่ใส่ `target` = ทุกเว็บ) |

### `GET /`

```json
{ "hostname": "82ca9edb9139", "service": "uptime-checker", "version": "a070465" }
```

### `GET /status`

```json
{
  "data": [
    { "target": "https://example.com", "ok": true, "statusCode": 200, "latencyMs": 163, "error": null, "checkedAt": "2026-12-02T09:10:43.349828Z" },
    { "target": "https://nothing.invalid", "ok": false, "statusCode": null, "latencyMs": 166, "error": "Get \"https://nothing.invalid\": dial tcp: lookup nothing.invalid on 10.43.0.10:53: no such host", "checkedAt": "2026-12-02T09:10:43.538731Z" }
  ]
}
```

- `ok` เป็น `true` เมื่อ status code ต่ำกว่า 400
- ถ้าเว็บไม่ตอบเลย (DNS ไม่เจอ, timeout, ต่อไม่ได้) `statusCode` จะเป็น `null` และมีข้อความใน `error` แทน
- ถ้ายังไม่เคยเช็คเลย จะได้ `{"data":[]}`
- ถ้า db มีปัญหา จะได้ `500 {"error":"db error"}` (รายละเอียดอยู่ใน log ไม่ส่งให้คนนอกเห็น)

## ฐานข้อมูล

ทั้ง api และ check สร้างตารางให้เองถ้ายังไม่มี ไม่ต้องสร้างเอง (ใช้ advisory lock กันการสร้างซ้อนกัน)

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

- **api เปิด port ก่อน แล้วค่อยรอ db** ระหว่างนั้น `/health` ตอบ 503 แอปลองต่อ db ใหม่ทุก 3 วิไปเรื่อยๆ จึงหายเองเมื่อ db พร้อม ไม่ต้อง restart
- **check แบบรอบเดียว** ลองต่อ db 10 ครั้ง (ประมาณ 30 วิ) ถ้าไม่ได้จะจบด้วย exit 1 ให้ตัวที่สั่งรัน (เช่น CronJob) ลองใหม่เอง **แบบวน** จะรอ db ไปเรื่อยๆ
- **เว็บล่มไม่ใช่ error ของโปรแกรม** check ยังจบด้วย exit 0 เพราะเว็บล่มเป็นแค่ผลการเช็ค แต่ถ้าบันทึกลง db ไม่ได้ จะจบด้วย exit 1
- **SIGTERM** ทั้ง api และ check ปิดตัวเองเรียบร้อยภายในไม่ถึง 1 วิ ไม่ต้องรอโดน kill
- **log** เป็น JSON บรรทัดละ 1 เหตุการณ์ ออกทาง stdout
- **ไม่เขียนไฟล์ลง disk เลย** จึงใช้ root filesystem แบบอ่านอย่างเดียวได้

## Image

[Dockerfile](Dockerfile) แบ่งเป็น 2 stage:

```
 Stage 1: builder  golang:1.27.4-alpine3.23
   go mod download -> go build (CGO_ENABLED=0, -s -w, version = COMMIT)
                          │ COPY --from=builder (only the binary)
                          ▼
 Stage 2: runtime  gcr.io/distroless/static-debian13:nonroot (pinned by digest)
   /services/uptime-checker  + CA certs + timezone data + user 65532
   NO shell, NO package manager, NO wget/curl
```

| เรื่อง | ค่า | ทำไม |
|---|---|---|
| ขนาด | ดาวน์โหลด 9.47 MB / หลังแตกไฟล์ 22.7 MB | Go compile เป็นไฟล์เดียว ไม่ต้องมี compiler หรือ runtime ใน image |
| user | `65532` (nonroot) | ไม่รันเป็น root |
| shell | ไม่มี | ถ้าถูกเจาะก็ไม่มีเครื่องมือให้ใช้ต่อ |
| `CGO_ENABLED=0` | binary แบบ static | distroless **static** ไม่มี library ภาษา C |
| `ARG COMMIT` + `-X main.version` | ฝัง commit sha ไว้ใน binary | รู้ว่า container ที่รันอยู่มาจาก commit ไหน |
| `ENTRYPOINT` + `CMD ["api"]` | โปรแกรมคงที่ งานเปลี่ยนได้ | image เดียวใช้ได้ทั้ง api และ checker |
| `.dockerignore` | ตัด `.git`, `.env`, `README.md`, compose ออก | Go จะพยายามอ่านข้อมูล git ตอน build ซึ่ง golang:alpine ไม่มีโปรแกรม git และกันความลับเข้า image |

build เองในเครื่อง (ปกติให้ CI build):

```bash
docker build --build-arg COMMIT=$(git rev-parse --short HEAD) -t uptime-checker:dev .
```

## รันด้วย Docker Compose

ต้องมี Docker และ Docker Compose plugin
compose ดึง image จาก GHCR ที่ CI build และสแกนไว้แล้ว (ปักด้วย digest) เครื่องที่รันจึงไม่ต้อง build เอง

| service | ทำอะไร |
|---|---|
| `db` | PostgreSQL 18 ข้อมูลอยู่ใน volume `pgdata` **ไม่เปิด port ออกนอกเครื่อง** |
| `api` | image เดียวกัน คำสั่ง `api` เปิดที่ `127.0.0.1:8090` เท่านั้น healthcheck ใช้คำสั่ง `health` ของแอป |
| `checker` | image เดียวกัน คำสั่ง `check` วนเช็คทุก 60 วิ |

**1. clone**

```bash
git clone https://github.com/nemeow0w0/uptime-checker.git && cd uptime-checker
```

**2. สร้างไฟล์ `.env`** ระบบจะสุ่มรหัสผ่านให้ ไม่ต้องพิมพ์และไม่ต้องเห็นรหัสเลย

```bash
(umask 077 && echo "PG_PASS=$(openssl rand -base64 32)" > .env)
```

ใส่วงเล็บไว้เพื่อให้ `umask 077` มีผลแค่คำสั่งนี้ ไม่ค้างไปทั้ง terminal

```bash
ls -l .env
```

ต้องเห็น `-rw-------` คืออ่านได้แค่เจ้าของไฟล์ ห้าม `cat` หรือเปิดไฟล์นี้ดู

**3. เปิด**

```bash
sudo docker compose up -d
```

```bash
sudo docker compose ps
```

รอจน api ขึ้น `(healthy)` (ประมาณ 15 วิ) ส่วน checker จะขึ้นแค่ `Up` เพราะไม่ได้กำหนด healthcheck ไว้

**4. ทดสอบ**

```bash
curl http://127.0.0.1:8090/status
```

ถ้า checker ดูเหมือนไม่ทำงาน ให้ดู log: `sudo docker compose logs checker` (ใช้**ชื่อ service** ไม่ใช่ชื่อ container)

**ปิด**

| คำสั่ง | ผลที่ได้ |
|---|---|
| `sudo docker compose stop` | หยุด container (ใช้เวลาไม่ถึง 1 วิ) |
| `sudo docker compose down` | ลบ container แต่ข้อมูลใน volume `pgdata` **ยังอยู่** |
| `sudo docker compose down -v` | ลบ volume ด้วย **ข้อมูลหายหมด** |

### อัปเดตเป็นเวอร์ชันใหม่ (compose)

1. push code แล้วรอ CI ผ่าน
2. หา digest ของ image ใหม่ (ดูจาก log ขั้น Push Image ใน CI หรือ `docker images --digests` หลัง pull)
3. แก้ `image:` ของ api และ checker ใน `compose.yaml` เป็น `ghcr.io/nemeow0w0/uptime-checker@sha256:<digest>`
4. บน lab01: `git pull` แล้ว `sudo docker compose up -d`

## CI

ไฟล์ [.github/workflows/ci.yml](.github/workflows/ci.yml) ทำงานทุกครั้งที่ push เข้า `main` บนเครื่องของ GitHub (`ubuntu-latest`)
**ยกเว้น** push ที่แก้แค่ `README.md` (`paths-ignore`) เพราะไม่ได้เปลี่ยน app

| ขั้น | ทำอะไร | ถ้าไม่ผ่าน |
|---|---|---|
| 1. Checkout | ดึง code พร้อมประวัติทั้งหมด (`fetch-depth: 0`) | - |
| 2. Gitleaks | หารหัสผ่านหรือ token ในทุก commit ที่เคยมี | หยุด ไม่ build |
| 3. Build | `docker build --build-arg COMMIT=<sha 7 ตัว>` ได้ image `ghcr.io/nemeow0w0/uptime-checker:<sha เต็ม>` | หยุด |
| 4. Trivy scan | สแกนช่องโหว่ระดับ HIGH และ CRITICAL | หยุด **ไม่ push** |
| 5. SBOM | Trivy สร้างรายการ package ทั้งหมดใน image (CycloneDX) | - |
| 6. Upload SBOM | เก็บไฟล์ `sbom.cdx.json` ไว้ที่หน้า run ส่วน **Artifacts** | - |
| 7. Login GHCR | ใช้ `GITHUB_TOKEN` ส่งผ่าน stdin | หยุด |
| 8. Push | ส่ง image ขึ้น GHCR | - |

- **SBOM ใช้ทำอะไร:** วันที่มีข่าวช่องโหว่ใน library ตัวไหน ค้นในไฟล์ SBOM ได้ทันทีว่า image ไหนมี library นั้น ไม่ต้องสแกนใหม่
- **การปักเวอร์ชัน:** action ทุกตัวปักด้วย commit SHA และ image ของเครื่องมือทุกตัวปักด้วย digest เพื่อกันการถูกสลับของ ก่อนใช้ SHA ใหม่ต้องตรวจว่ามีอยู่จริงใน repo ของ action นั้น:

```bash
git ls-remote --tags https://github.com/actions/upload-artifact
```

- **ใช้ action ของคนนอกให้น้อยที่สุด:** สร้าง SBOM ด้วย Trivy ที่มีอยู่แล้ว แทนการเพิ่ม action ตัวใหม่ เพราะทุก step ใน job เข้าถึง token ที่ push image ได้

## รันบน Kubernetes

ต้องมี k3s รันอยู่แล้ว (วิธีติดตั้งดูได้ที่ [devops-lab](https://github.com/nemeow0w0/devops-lab)) และเครื่องต้องเปิด AppArmor (Ubuntu เปิดไว้เป็นค่าเริ่มต้น)

| ไฟล์ | สร้างอะไร |
|---|---|
| `k8s/namespace.yaml` | namespace `uptime` บังคับกฎ Pod Security ระดับ `restricted` |
| `k8s/apparmor/uptime-db` | AppArmor profile ของ db (ติดตั้งลงเครื่อง ไม่ได้ใช้ `kubectl apply`) |
| `k8s/db.yaml` | PVC 1Gi + Deployment `db` (1 ตัว, `Recreate`) + Service `db` |
| `k8s/api.yaml` | Deployment `api` (2 ตัว, ปัก image ด้วย digest) + Service `api` |
| `k8s/checker.yaml` | CronJob `checker` ทุก 5 นาที เช็ครอบเดียวแล้วจบ |
| `k8s/networkpolicy.yaml` | ขาเข้า: ปิดทั้งหมด → db รับเฉพาะ api และ checker → api รับที่ port 8090 |
| `k8s/networkpolicy-egress.yaml` | ขาออก: ปิดทั้งหมด → api ออกได้แค่ db + DNS → checker ออกได้แค่ db + DNS + internet 443 (ยกเว้น IP ภายใน) |
| `k8s/rbac.yaml` | ServiceAccount `deployer` ที่ทำได้แค่ดูและแก้ Deployment |
| Secret `uptime-db` | **ไม่มีไฟล์** สร้างด้วยคำสั่งบนเครื่องเท่านั้น |

### ใครคุยกับใครได้

```
 lab01 ──port-forward──> Service api :8090 ──> pod api x2
                                                   │ TCP 5432
                                                   ▼
 CronJob checker ──> pod checker ──TCP 5432──> Service db ──> pod db ──> PVC pgdata
                         │
                         └──TCP 443──> internet only
                                       (not 10.0.0.0/8, 172.16.0.0/12, 192.168.0.0/16,
                                        169.254.0.0/16, 127.0.0.0/8)

 every pod ──UDP/TCP 53──> CoreDNS (kube-system)
 db ──> nothing (no egress at all)
```

ทางอื่นทั้งหมดถูกปิด การตัด `169.254.0.0/16` กันไม่ให้ checker ถูกหลอกไปขอกุญแจจาก metadata ของ cloud (SSRF)

### ติดตั้ง (ต้องทำตามลำดับนี้)

รันทีละบรรทัด

**1. ติดตั้ง AppArmor profile** (ทำครั้งเดียวต่อเครื่อง ต้องทำก่อน db จะเริ่มได้)

```bash
sudo cp k8s/apparmor/uptime-db /etc/apparmor.d/uptime-db
```

```bash
sudo apparmor_parser -r /etc/apparmor.d/uptime-db
```

```bash
sudo aa-status | grep uptime-db
```

**2. สร้าง namespace ก่อน** (Secret ต้องมี namespace ให้ลงก่อน)

```bash
kubectl apply -f k8s/namespace.yaml
```

**3. สร้าง Secret** ระบบจะสุ่มรหัสผ่านให้ ไม่มีรหัสโผล่บนจอ

```bash
kubectl create secret generic uptime-db -n uptime --from-literal=PG_PASS="$(openssl rand -base64 24)"
```

**4. ที่เหลือทั้งหมด** (apply ทั้งโฟลเดอร์ จะได้ไม่ลืมไฟล์ไหน)

```bash
kubectl apply -f k8s/
```

```bash
kubectl get pods -n uptime
```

ต้องเห็น api 2 ตัวและ db 1 ตัว ทุกตัว `1/1 Running` (api อาจเป็น `0/1` ช่วงแรกระหว่างรอ db แล้วจะเป็น `1/1` เอง)

### ทดสอบจาก lab01 (ใช้ 2 หน้าต่าง)

**หน้าต่าง 1** เปิดทางเข้าชั่วคราว แล้วปล่อยค้างไว้:

```bash
kubectl port-forward svc/api 8090:8090 -n uptime
```

ถ้าขึ้น `address already in use` แปลว่ามีโปรแกรมอื่นใช้ port 8090 บน lab01 อยู่ (เช่น compose) ให้ใช้ port อื่นฝั่ง lab01 เช่น `18090:8090`

**หน้าต่าง 2**:

```bash
curl http://127.0.0.1:8090/health
```

**สั่ง checker ให้รันทันที** (ไม่ต้องรอ 5 นาที):

```bash
kubectl create job --from=cronjob/checker manual-1 -n uptime
```

```bash
kubectl logs job/manual-1 -n uptime
```

ต้องเห็น `round done` แล้ว `curl /status` จะเห็นทั้ง 2 เว็บ job ที่สร้างแบบนี้ถูกนับรวมใน history ของ CronJob (เก็บไว้ 3 ตัว) จึงถูกลบให้เองเมื่อครบ

### ตรวจข้างใน pod (image ไม่มี shell)

ใช้ `kubectl exec` ไม่ได้ เพราะ image ไม่มี `sh` ให้แนบ container เครื่องมือเข้าไปชั่วคราวแทน:

```bash
kubectl debug -it <ชื่อ pod api> -n uptime --image=busybox:1.37 --target=api --profile=restricted
```

- `--profile=restricted` จำเป็น เพราะ profile เริ่มต้นขอสิทธิ์ `SYS_PTRACE` ซึ่ง Pod Security `restricted` ไม่ยอมให้
- debug container ใช้ network เดียวกับ api จึงใช้ทดสอบ NetworkPolicy ได้ เช่น `nc -zv -w 5 db 5432` (ต้องได้ `open`) และ `wget -T 5 http://example.com` (ต้องถูกปฏิเสธ)
- ⚠️ ทุกคำสั่งใน debug session ถูกบันทึกลง log ห้ามพิมพ์ความลับ
- debug container ลบออกจาก pod ไม่ได้ ถ้าอยากให้ pod สะอาดให้ลบ pod นั้น Deployment จะสร้างตัวใหม่ให้

### อัปเดตแอปเป็นเวอร์ชันใหม่

1. Windows: แก้ code → commit → push แล้วรอ CI ผ่าน
2. เปิด log ของขั้น **Push Image** ใน CI จะเห็นบรรทัด `digest: sha256:...`
3. Windows: แก้ `image:` ทั้งใน `k8s/api.yaml` และ `k8s/checker.yaml` → commit → push
4. lab01: `git pull` แล้ว `kubectl apply -f k8s/`

K8s จะค่อยๆ เปลี่ยน api ทีละตัว ระบบจึงไม่หยุดตอบระหว่างอัปเดต

### Backup / Restore (K8s)

ใช้สคริปต์ [scripts/backup-db.sh](scripts/backup-db.sh) รันบน lab01:

```bash
./scripts/backup-db.sh
```

ได้ไฟล์ `~/backups/uptime/uptime-YYYYMMDD-HHMMSS.sql.gz`

| env | ค่าเริ่มต้น | ความหมาย |
|---|---|---|
| `NAMESPACE` | `uptime` | namespace ของ db |
| `BACKUP_DIR` | `$HOME/backups/uptime` | ที่เก็บไฟล์ |
| `KEEP_DAYS` | `7` | ลบ backup ที่เก่ากว่ากี่วัน |

สคริปต์กันปัญหาอะไรบ้าง:

| ส่วนในสคริปต์ | กันอะไร |
|---|---|
| `set -o pipefail` | ถ้า `pg_dump` พังแต่ `gzip` ผ่าน ทั้งบรรทัดจะไม่จบด้วย exit 0 (ถ้าไม่มี จะได้ไฟล์เปล่า 20 byte ที่ดูเหมือน backup สำเร็จ) |
| เขียนลง `.part` → `gzip -t` → `mv` | ไฟล์ทุกไฟล์ที่ได้ชื่อจริงคือไฟล์ที่เขียนครบและไม่เสีย ถ้าพังกลางทาง `trap` จะลบ `.part` ทิ้ง |
| `umask 077` | ไฟล์ backup เป็นสิทธิ์ 600 อ่านได้แค่เจ้าของ |
| `find -name 'uptime-*.sql.gz' -mtime +N -delete` | ลบเฉพาะ backup ของสคริปต์นี้ ไม่ลบไฟล์อื่นในโฟลเดอร์ |

> ⚠️ ตอนนี้ backup อยู่บนเครื่องเดียวกับ db ถ้าเครื่องพัง backup จะหายไปด้วย (ยังไม่มีสำเนาไว้ที่อื่น)

#### ซ้อม restore (ไม่แตะข้อมูลจริง)

restore ลงฐานข้อมูลแยก `uptime_restore` แล้วเทียบจำนวนแถวกับของจริง:

```bash
latest=$(ls -1t ~/backups/uptime/uptime-*.sql.gz | head -1)
```

```bash
kubectl exec deploy/db -n uptime -- psql -U uptime -d postgres -c "CREATE DATABASE uptime_restore"
```

```bash
zcat "$latest" | kubectl exec -i deploy/db -n uptime -- psql -U uptime -d uptime_restore -v ON_ERROR_STOP=1 -q
```

```bash
kubectl exec deploy/db -n uptime -- psql -U uptime -d uptime_restore -tAc "SELECT count(*), max(id) FROM checks"
```

เปลี่ยน `368` เป็น `max(id)` ที่ได้จากคำสั่งก่อนหน้า:

```bash
kubectl exec deploy/db -n uptime -- psql -U uptime -d uptime -tAc "SELECT count(*) FROM checks WHERE id <= 368"
```

จำนวนแถวต้องเท่ากัน ส่วนจำนวนแถวทั้งหมดของ db จริงจะมากกว่า เพราะ checker เขียนข้อมูลเพิ่มหลังจาก backup เสร็จ เสร็จแล้วลบฐานข้อมูลทดสอบ:

```bash
kubectl exec deploy/db -n uptime -- psql -U uptime -d postgres -c "DROP DATABASE uptime_restore"
```

| จุดที่พลาดง่าย | ผลที่เกิด |
|---|---|
| ลืม `-i` | ข้อมูลไม่ถูกส่งเข้า pod ได้ exit 0 แต่ไม่ได้ restore อะไรเลย (ลองแล้ว: `relation "checks" does not exist`) |
| ไม่ใส่ `-v ON_ERROR_STOP=1` | psql ทำต่อแม้ SQL จะ error และจบด้วย exit 0 |
| ใช้ `-U postgres` | db นี้ไม่มี user `postgres` ต้องใช้ `-U uptime` |

#### กู้ข้อมูลจริง

> ⚠️ ขั้นตอนนี้**ยังไม่ได้ซ้อม** ที่ซ้อมแล้วคือแบบ restore ลงฐานข้อมูลแยกด้านบน

ต้องหยุดตัวที่เขียนข้อมูลก่อน เพราะ `DROP DATABASE` ทำไม่ได้ถ้ายังมีคนต่ออยู่ และถ้า api ต่อเข้ามาก่อน restore เสร็จ จะสร้างตาราง `checks` เปล่าขึ้นมาก่อน ทำให้ restore error

```bash
kubectl scale deploy/api -n uptime --replicas=0
kubectl patch cronjob checker -n uptime -p '{"spec":{"suspend":true}}'
```

```bash
kubectl exec deploy/db -n uptime -- psql -U uptime -d postgres -c "DROP DATABASE uptime"
kubectl exec deploy/db -n uptime -- psql -U uptime -d postgres -c "CREATE DATABASE uptime"
zcat "$latest" | kubectl exec -i deploy/db -n uptime -- psql -U uptime -d uptime -v ON_ERROR_STOP=1 -q
```

```bash
kubectl patch cronjob checker -n uptime -p '{"spec":{"suspend":false}}'
kubectl scale deploy/api -n uptime --replicas=2
```

## การทดสอบ (ผลจริง)

ทดสอบบน lab01 วันที่ 2026-12-02

### Image

| ทดสอบ | คำสั่ง | ผลที่ได้ |
|---|---|---|
| ขนาด | `docker images` | ดาวน์โหลด 9.47 MB / หลังแตกไฟล์ 22.7 MB ✅ |
| เวอร์ชัน | `docker run --rm <image จาก CI> version` | `a070465` ตรงกับ commit ✅ |
| ไม่มี shell | `docker run --rm --entrypoint sh <image>` | `exec: "sh": executable file not found` ✅ |
| ไม่ใช่ root | `docker inspect --format='{{.Config.User}}' <image>` | `65532` ✅ |

### Compose

| ทดสอบ | ผลที่ได้ |
|---|---|
| api healthcheck | `(healthy)` ภายใน 14 วิ ✅ |
| `/status` | example.com `ok: true` (200) / nothing.invalid `ok: false` (`no such host`) ✅ |
| port ที่เปิด (`ss -ltnp`) | มีแค่ `127.0.0.1:8090` ไม่มี 5432 ✅ |
| สิทธิ์ `.env` | `-rw-------` ✅ |
| `time docker compose stop` | `real 0m0.319s` ✅ |

### CI

| ทดสอบ | ผลที่ได้ |
|---|---|
| run บน `ubuntu-latest` | เขียวทุกขั้น (55 วิ) ✅ |
| Gitleaks | `7 commits scanned`, `no leaks found` ✅ |
| Trivy | ไม่พบ HIGH/CRITICAL ✅ |
| SBOM | มี `github.com/jackc/pgx/v5` `v5.13.0` ไม่มี Go compiler และไม่มี package ของ alpine (อยู่ใน stage builder ที่ถูกทิ้ง) ✅ |
| push ที่แก้แค่ README | ไม่มี run ใหม่ ✅ |
| ดึง image จาก GHCR | ดึงได้โดยไม่ต้อง login ✅ |

### Kubernetes

| ทดสอบ | วิธี | ผลที่ได้ |
|---|---|---|
| Pod Security | `kubectl get ns uptime --show-labels` | `enforce/warn/audit=restricted` ✅ |
| Secret | `kubectl describe secret uptime-db -n uptime` | เห็นแค่ `PG_PASS: 32 bytes` ✅ |
| AppArmor | `journalctl -k \| grep DENIED \| grep uptime-db` หลังแก้ profile | ไม่มีบรรทัดใหม่ ✅ |
| readiness | scale db เป็น 0 แล้วกลับเป็น 1 | api `0/1` → `1/1` ✅ |
| liveness ไม่ขึ้นกับ db | ดู RESTARTS ระหว่างทดสอบข้างบน | ยังเป็น `0` ✅ |
| db ปิดตัวเรียบร้อย | scale เป็น 0 | `Completed` ภายใน 1 วิ ✅ |
| CronJob | รอรอบตามเวลา | pod `Completed`, log `round done total 2 down 1` ✅ |
| เก็บประวัติ | `kubectl get jobs` หลังผ่านไปหลายรอบ | เหลือ 3 ตัว ✅ |
| NetworkPolicy ขาเข้า | checker ที่ยังไม่มี label `app: checker` | `connection refused` ✅ |
| NetworkPolicy ขาออก (api) | `kubectl debug` แล้ว `wget http://example.com` | `Connection refused` ✅ |
| api ยังต่อ db และ DNS ได้ | `kubectl debug` แล้ว `nc -zv db 5432` / `nslookup` | `open` / ตอบจาก `10.43.0.10` ✅ |
| checker ยังออก internet ได้ | job หลังใส่ Egress | example.com `ok: true` ✅ |

### สคริปต์ (2026-12-04)

| ทดสอบ | วิธี | ผลที่ได้ |
|---|---|---|
| check-health ไม่ใส่ URL | `./scripts/check-health.sh` | แสดงวิธีใช้, exit 2 ✅ |
| check-health หลาย URL | `/health`, `/nothing`, `https://nothing.invalid` | `OK 200` / `FAIL 404` / `FAIL 000`, `1/3 OK`, exit 1 ✅ |
| backup | `./scripts/backup-db.sh` | `backup OK`, ไฟล์ `-rw-------` ✅ |
| backup ที่ต้องพัง | `NAMESPACE=wrong ./scripts/backup-db.sh` | exit 1, ไม่มีไฟล์ใหม่ และไม่มี `.part` ค้าง ✅ |
| ลบ backup เก่า | สร้างไฟล์ปลอมอายุ 10 วันด้วย `touch -d "10 days ago"` แล้วรันสคริปต์ | ไฟล์ปลอมถูกลบ ส่วนไฟล์ที่ชื่อไม่ตรง pattern ยังอยู่ ✅ |
| ซ้อม restore | restore ลง `uptime_restore` | 368 แถว ตรงกับ `id <= 368` ใน db จริง (368/368), restore ใช้เวลา 0.135 วินาที ✅ |
| restore ที่ลืม `-i` | ไม่ใส่ `-i` | exit 0 แต่ไม่มีตารางเลย (เป็นสาเหตุที่ต้องเทียบจำนวนแถวทุกครั้ง) ✅ |

## ปัญหาที่เคยเจอ

| อาการ | สาเหตุ | แก้ |
|---|---|---|
| Postgres ใน K8s ค้างตอนเริ่มครั้งแรก api ได้ `connection refused` ทั้งที่ db ขึ้น `1/1` | kernel เรียงชื่อใน AppArmor label ตามตัวอักษร label จริงจึงเป็น `unconfined//&uptime-db` ไม่ตรงกับกฎ `uptime-db//&unconfined` ที่ copy มา Postgres เลยส่ง signal หากันไม่ได้ | เขียนกฎให้ตรงกับ `peer=` ที่เห็นใน `journalctl -k \| grep DENIED` |
| แก้ AppArmor แล้ว restart db ก็ยังไม่มี database `uptime` | initdb เขียนไฟล์ลง PVC ไปแล้ว Postgres จึงข้ามการตั้งค่าครั้งแรก | ลบ Deployment db → ลบ PVC → apply ใหม่ (ทำได้เฉพาะตอนยังไม่มีข้อมูลจริง) |
| healthcheck ของ api ใน compose ไม่ผ่าน | `CMD-SHELL` ต้องใช้ `/bin/sh` แต่ image ไม่มี | ใช้ `["CMD", "/services/uptime-checker", "health"]` |
| checker ต่อ db ไม่ได้ (`connection refused`) | NetworkPolicy อนุญาตเฉพาะ label `app: api` | เพิ่ม `app: checker` ใน policy **และ**ติด label นี้ใน template ของ CronJob |
| policy กันอยู่แต่ได้ `refused` ไม่ใช่ timeout | NetworkPolicy ของ k3s ตอบกลับแบบ REJECT | แยกสาเหตุโดยเทียบกับ pod ที่ควรผ่าน |
| pod ใหม่ถูกปฏิเสธครั้งแรก แล้วครั้งต่อไปผ่าน | k3s ใช้เวลาเล็กน้อยกว่ากฎจะมีผลกับ IP ของ pod ใหม่ | แอปลองต่อ db ใหม่อยู่แล้ว จึงไม่ต้องแก้ |
| `kubectl debug` ขึ้น `Forbidden: violates PodSecurity` | profile เริ่มต้นขอ `SYS_PTRACE` | ใส่ `--profile=restricted` |
| `pg_dump` ชื่อ db ผิด แต่ได้ exit 0 และไฟล์ 20 byte | exit code ของ pipe คือของคำสั่งตัวสุดท้าย (`gzip`) | `set -o pipefail` |
| สคริปต์ขึ้น `Permission denied` หลัง `git pull` | commit ไฟล์จาก Windows เป็น `100644` | `git add --chmod=+x` แล้ว commit ใหม่ (ไม่ `chmod` บน lab01) |

## ความปลอดภัย

- API นี้**ไม่มีระบบยืนยันตัวตน** ใช้ในเครือข่ายที่ไว้ใจได้เท่านั้น ห้ามเปิด port ออก internet
- รหัสผ่าน db ไม่เคยอยู่ใน Git: compose อ่านจาก `.env` (สิทธิ์ 600) ส่วน K8s อ่านจาก Secret ที่สร้างบนเครื่องด้วย `openssl`
- **image:** distroless ไม่มี shell รันด้วย user 65532 ปัก base image ด้วย digest
- **CI:** Gitleaks + Trivy ก่อน push ทุกครั้ง, เก็บ SBOM, action และ image ของเครื่องมือปักด้วย SHA/digest ที่ตรวจแล้วว่ามีจริง, token มีสิทธิ์แค่ `contents: read` + `packages: write`
- **compose:** db ไม่เปิด port, api เปิดแค่ `127.0.0.1`
- **K8s:**
  - Pod Security `restricted`, seccomp `RuntimeDefault`, ตัด capabilities ทั้งหมด, ห้ามยกระดับสิทธิ์
  - root filesystem อ่านอย่างเดียว (api, checker), ไม่มี token ของ K8s ใน pod, มี resource limits ทุกตัว
  - AppArmor profile ของ db ที่เปิดเฉพาะสิ่งที่จำเป็น (ไม่ใช้ Unconfined)
  - NetworkPolicy ทั้งขาเข้าและขาออก, checker เข้า IP ภายในและ metadata ของ cloud ไม่ได้ (กัน SSRF)
- SQL ใช้ parameter (`$1`, `$2`) แยกค่าออกจากคำสั่ง กัน SQL injection และ error ของ db ไม่ถูกส่งให้คนนอกเห็น

## รันแบบไม่ใช้ Docker

ใช้ตอนพัฒนา ต้องมี Go 1.26 ขึ้นไป และ PostgreSQL ที่ต่อได้ ตั้งค่าผ่าน environment variable (แอป**ไม่ได้**อ่านไฟล์ `.env` เอง)

```bash
export PGHOST=127.0.0.1 PGPORT=5432 PGUSER=uptime PGDATABASE=uptime
```

```bash
read -rs PGPASSWORD && export PGPASSWORD
```

(`read -rs` รับรหัสโดยไม่แสดงบนจอ และไม่บันทึกลงประวัติคำสั่ง)

```bash
go run . api
```

อีกหน้าต่างหนึ่ง (ตั้ง env ชุดเดียวกัน):

```bash
TARGETS=https://example.com go run . check
```

build เป็นไฟล์พร้อมใส่เวอร์ชัน:

```bash
go build -ldflags "-X main.version=$(git rev-parse --short HEAD)" -o uptime-checker .
```

## โครงสร้างโปรเจกต์

```
uptime-checker/
├── main.go                       # เลือกคำสั่ง (api / check / health / version), อ่าน env
├── api.go                        # HTTP API และ graceful shutdown
├── check.go                      # เช็คเว็บและบันทึกผล
├── db.go                         # ต่อ db และสร้างตาราง
├── go.mod / go.sum               # dependency (pgx v5)
├── Dockerfile                    # multi-stage -> distroless
├── .dockerignore
├── compose.yaml                  # db + api + checker (image จาก GHCR ปักด้วย digest)
├── .github/workflows/ci.yml      # gitleaks -> build -> trivy -> SBOM -> push
├── .gitattributes                # ไฟล์ .sh ใช้ LF เสมอ (กัน CRLF จาก Windows)
├── scripts/
│   ├── check-health.sh           # เช็ค URL หลายตัว, exit 1 ถ้ามีตัวไหนไม่ใช่ 200
│   └── backup-db.sh              # pg_dump จาก pod -> .sql.gz + ลบ backup เก่า
└── k8s/
    ├── namespace.yaml
    ├── db.yaml
    ├── api.yaml
    ├── checker.yaml              # CronJob
    ├── networkpolicy.yaml        # ขาเข้า
    ├── networkpolicy-egress.yaml # ขาออก
    ├── rbac.yaml
    └── apparmor/uptime-db        # AppArmor profile ของ db
```
