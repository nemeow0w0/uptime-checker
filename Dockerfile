# ── Build stage ──
FROM golang:1.27.4-alpine3.23 AS builder

WORKDIR /apps

COPY go.mod ./
COPY go.sum ./
RUN go mod download

COPY . .
ARG COMMIT=dev
RUN CGO_ENABLED=0 go build -ldflags="-s -w -X main.version=${COMMIT}" -o /uptime-checker .


# ── Run stage ──
FROM gcr.io/distroless/static-debian13:nonroot@sha256:8ce6dd87e9823c5b48dcfb2c8604714ccb351ce59607327bcc4957448da279b5   
WORKDIR /services

COPY --from=builder /uptime-checker .
ENV PORT=8090
EXPOSE 8090

ENTRYPOINT ["/services/uptime-checker"]
CMD ["api"]