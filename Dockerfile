FROM golang:1.24-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/fleetroll ./cmd/fleetroll

FROM alpine:3.22
RUN addgroup -S fleetroll && adduser -S -G fleetroll fleetroll
WORKDIR /app
RUN mkdir -p /app/data && chown -R fleetroll:fleetroll /app
COPY --from=build /out/fleetroll /usr/local/bin/fleetroll
USER fleetroll
ENV FLEETROLL_ADDRESS=0.0.0.0:8080
ENV FLEETROLL_DATABASE=/app/data/fleetroll.db
EXPOSE 8080
VOLUME ["/app/data"]
ENTRYPOINT ["fleetroll"]

