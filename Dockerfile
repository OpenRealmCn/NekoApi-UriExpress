FROM node:24-alpine@sha256:0b019592717d952c939500c73f855a8441f7b6d0b9ad4b4cdcaf086c7de477c4 AS frontend
WORKDIR /src/web
COPY web/package*.json ./
RUN npm ci --no-fund --no-audit
COPY web/ ./
RUN npm run build

FROM golang:1.26.12-alpine@sha256:d8fb4fff81351d1107e8cf6e1e542e556dcb78bb55e70631c65813e4a4e685dd AS backend
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY internal/ internal/
COPY main*.go config.example.yaml ./
COPY --from=frontend /src/web/dist web/dist
ENV CGO_ENABLED=0
RUN go mod verify && go test -mod=readonly ./... && go build -mod=readonly -trimpath -ldflags="-s -w" -o /uriexpress .

FROM nginx:1.30-alpine@sha256:83cc137be6094da4a311e2882a048eb15d463ff06250f4c05dd611d27468bdce
RUN apk add --no-cache ca-certificates
COPY --from=backend /uriexpress /usr/local/bin/uriexpress
COPY deploy/gateway.sh /usr/local/bin/gateway.sh
WORKDIR /app
ENTRYPOINT ["uriexpress"]
