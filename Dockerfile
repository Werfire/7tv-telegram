FROM golang:1.25-bookworm as build

WORKDIR /app

COPY . .
RUN CGO_ENABLED=0 go build -o bot

FROM gcr.io/distroless/base

COPY --from=build /app/bot /

# Mount a volume at /data to keep stats between deployments.
ENV DB_PATH=/data/stats.db

ENTRYPOINT ["/bot"]
