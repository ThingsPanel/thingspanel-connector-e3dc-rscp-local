FROM golang:1.22-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/app .
FROM alpine:3.20
RUN apk add --no-cache ca-certificates
COPY --from=build /out/app /app
COPY licenses /licenses/third-party/
COPY LICENSE LICENSE_SCOPE.md NOTICE /licenses/
COPY --from=build /usr/local/go/LICENSE /licenses/third-party/go-build-toolchain-LICENSE.txt
COPY --from=build /usr/local/go/PATENTS /licenses/third-party/go-build-toolchain-PATENTS.txt
USER 65534:65534
EXPOSE 9001
ENTRYPOINT ["/app"]
