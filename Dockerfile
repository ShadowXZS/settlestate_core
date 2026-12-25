# syntax=docker/dockerfile:1.7

# Stage 1: Build the local-first React/TypeScript/Vite SPA (includes web/public/logo.png).
FROM node:22-alpine AS web-builder
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY web/ ./
RUN npm run build

# Stage 2: Build the static Go binary with go:embed SPA assets and zero CGO.
FROM golang:1.24-alpine AS go-builder
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/ ./cmd/
COPY internal/ ./internal/
COPY --from=web-builder /src/web/dist ./cmd/server/dist
RUN CGO_ENABLED=0 GOOS=linux go build -tags timetzdata -trimpath -ldflags="-s -w" -o /out/settlestate-core ./cmd/server

# Stage 3: Minimal non-root runtime image with zero Node.js and zero shell.
FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=go-builder /out/settlestate-core /settlestate-core
EXPOSE 8080
USER 65532:65532
HEALTHCHECK --interval=10s --timeout=3s --start-period=5s --retries=3 CMD ["/settlestate-core", "-healthcheck"]
ENTRYPOINT ["/settlestate-core"]
