# Build stage — toolchain + ca-certificates (нужен для bundle в финальный образ).
FROM golang:1.23-alpine AS build
RUN apk add --no-cache ca-certificates
WORKDIR /src
COPY main.go .
RUN go mod init shim \
 && CGO_ENABLED=0 go build -ldflags='-s -w' -trimpath -o /out/shim main.go

# Финальный — scratch с одним бинарём + CA bundle для https → meta.farwydi.dev.
FROM scratch
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
COPY --from=build /out/shim /shim
USER 65532:65532
EXPOSE 8080
ENTRYPOINT ["/shim"]
