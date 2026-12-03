# Build time
FROM golang:1.26.3-alpine AS builder

WORKDIR /app

COPY go.mod go.sum ./

RUN go mod download

COPY . .

ARG APP

RUN CGO_ENABLED=0 go build \
    -ldflags="-s -w" \
    -o /server ./cmd/${APP}

# Run time
FROM gcr.io/distroless/static-debian13:nonroot

COPY --from=builder /server /server

USER 65532:65532

ENTRYPOINT ["/server"]