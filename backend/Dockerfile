# Build từ thư mục backend/: docker build -t hfoto-api:<phiên bản> backend

FROM golang:1.26.12-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG VERSION=dev
# Binary tĩnh: migration, font và trang album đều nhúng sẵn bên trong.
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /out/api ./cmd/api

# alpine chứ không phải scratch: cần chứng thư gốc để gọi Google/Apple, và wget cho
# healthcheck.
FROM alpine:3.25.1
RUN apk add --no-cache ca-certificates && adduser -D -H -u 10001 hfoto
COPY --from=build /out/api /usr/local/bin/api
USER 10001:10001
ENV APP_ENV=production API_ADDR=:8080
EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/api"]
