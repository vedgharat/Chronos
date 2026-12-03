FROM node:26.13.1-bookworm-slim@sha256:0042e17d232a87a2cd485be1da7900fca4d10a4ad11b29e9285da1d2e54798c9 AS frontend
WORKDIR /source/web
COPY web/package.json web/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY web/ .
RUN npm run build

FROM golang:1.27.4-bookworm@sha256:ce59b41415e2524ae99926fe1f37ce48ba8c194dcbd2a56a65436cdcefa2bd34 AS backend
WORKDIR /source
ENV CGO_ENABLED=0 GOTELEMETRY=off
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN install -d -m 0700 -o 65532 -g 65532 /runtime/data && \
    go build -trimpath -o /out/server ./cmd/server && \
    go build -trimpath -o /out/chronos ./cmd/chronos && \
    go build -trimpath -o /out/worker ./cmd/worker

FROM scratch
COPY --from=backend /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
# Copy the data directory as an entry so the runtime keeps its private mode.
COPY --from=backend --chown=65532:65532 /runtime/ /
COPY --from=backend /out/ /
COPY --from=frontend /source/web/dist /web
COPY LICENSE THIRD_PARTY_NOTICES.md /licenses/
USER 65532:65532
EXPOSE 8080
ENTRYPOINT ["/server"]
