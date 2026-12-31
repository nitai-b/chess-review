# Everything is built on the machine's own system, also for the other one.
FROM --platform=$BUILDPLATFORM node:24-slim AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web/ ./
RUN npm run build

FROM --platform=$BUILDPLATFORM golang:1.27 AS build
ARG TARGETOS TARGETARCH VERSION=dev
WORKDIR /src
COPY scripts/get-stockfish.sh scripts/
RUN ./scripts/get-stockfish.sh $TARGETOS-$TARGETARCH /out/app/stockfish
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=web /src/web/dist web/dist
COPY --from=web /src/web/node_modules web/node_modules
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -w -X main.version=$VERSION" -o /out/app/chess-review . \
 && ./scripts/licenses.sh > /out/app/THIRD-PARTY-LICENSES.txt && cp LICENSE /out/app/ && mkdir -p /out/data

FROM gcr.io/distroless/base-debian13:nonroot
LABEL org.opencontainers.image.source=https://github.com/nitai-b/chess-review \
      org.opencontainers.image.description="Free, open source game review for your chess.com games" \
      org.opencontainers.image.licenses=GPL-3.0-or-later
COPY --from=build /out/app /app
COPY --from=build --chown=nonroot:nonroot /out/data /data
ENV PATH=/app:/usr/bin:/bin XDG_DATA_HOME=/data
VOLUME /data
EXPOSE 7071
ENTRYPOINT ["/app/chess-review"]
CMD ["-addr", "0.0.0.0:7071"]
