FROM node:24-alpine AS frontend
WORKDIR /src/web
COPY web/package*.json ./
RUN npm ci --no-fund --no-audit
COPY web/ ./
RUN npm run build

FROM golang:1.26-alpine AS backend
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY internal/ internal/
COPY main.go config.example.yaml ./
COPY --from=frontend /src/web/dist web/dist
ENV CGO_ENABLED=0
RUN go test ./... && go build -trimpath -ldflags="-s -w" -o /uriexpress .

FROM nginx:1.30-alpine
RUN apk add --no-cache ca-certificates
COPY --from=backend /uriexpress /usr/local/bin/uriexpress
COPY deploy/gateway.sh /usr/local/bin/gateway.sh
WORKDIR /app
ENTRYPOINT ["uriexpress"]
